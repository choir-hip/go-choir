# Service VMs: the build plan for the general case, on two hosts

Standing: undecided | kind: wanted | settled-by: nothing yet; one agent's reading of the code at origin/main (cd3122887) on 2026-12-06, amended the same day after two review seats (both CHANGE FIRST, section "Review, 2026-12-06") and again after a second read of seat 2 (revision 3); the owner has not accepted it

Re-grounds [the service VM kind](service-vm-kind-2026-11-28.md) (option C, failure list F1 to F19, landings 2 to 7) and section 9.4 of [multi-host](multi-host-2026-12-02.md) against the code as it is today: Node B is home, Node A is a site that runs all six computers on home's signed instructions. The owner's ruling of 2026-12-06: "We just need to accelerate running arbitrary VMs in the Choir platform on Node A and Node B. I don't want a special case. We just need to build the general case."

File:line references are to a scratch export of `origin/main`; a line number is a pointer, not a proof. "Not re-read" marks a claim of the old design I did not open again. Nothing was run on a host. The only thing run is a pure `nix eval` of a service image on a laptop (U8, appendix).

## Changes in revision 3

For the builders already working (`svc-contract` on I0, `svc-digest` on S0): re-read only these. Section numbers are unchanged; I0.14 is new. Details are in the sections named.

**I0 (contract):**
- **I0.1** `CheckPrincipalVM` is narrowed: it ties a *service* id to its derived VM id; for a computer it only refuses a `service-*` VM id (the claim that every id is tied to its VM id is withdrawn: today only home's signature and `bind`'s first-binder-wins do that). New paragraph: the tap name of any VM id, including `service-<name>`, is `vm-` plus 12 characters (quoted from `tapNameForVMID`), so the IPv6 drop covers it; `CHOIR-SVC-<tap>` is 25 characters.
- **I0.2** `ServiceStartSpec` loses nothing and gains `ReplacesBootEpoch`; its placement epoch is the instruction's only (no duplicate in the body). New: `ServiceStopRequest`, `ServiceRestartRequest`, the status query, JSON fixtures, canonical `Digest` rule (nil and empty lists equal), `BootEpoch > 0`.
- **I0.3** New codes: `image_not_current`, `already_running`, `restart_required`, `nothing_to_restart`, `starting`, `site_change_refused`.
- **I0.4** `siteOpKind` holds exactly the registered operations; future operations are listed in a `deferredServiceOps` test list, not in the table.
- **I0.5** `RunningImage` is services-only (computers keep `RunningRelease`/`LaunchRelease`); `Kind` and `ObeyedEpoch` are for both; `ServiceStatus` gains `CeilingImage`; budget units fixed; `service_status` is read-only and never binds.
- **I0.6** The ceiling file gains `image` (the site's own current image per service) and `min_free_mem_mib`, drops `reach`, has JSON tags and a fixture; the order of `StartService`'s checks is fixed; the trust assumption is stated.
- **I0.7** Items 1, 2, 3, 4, 5, 7, 8, 9, 10 rewritten: recovery by `service_restart`, tombstones never supervised, the catalog is the only `desired`, the hold is derived from stored restart times, the empty kind means computer and an inconsistent record fails closed, the MemAvailable floor and release on every failure path, **the role fence is now in code in slice 1** (item 9), image skew handling (item 10).
- **I0.8** `ServiceConfig` gains `BootEpoch`; the guest contract and the exact kernel command line are written; `ServiceLaunchRecord` has JSON tags; the `ServiceReach` copy and its mapping are specified.
- **I0.9** The CHECK no longer constrains a service's state, stuck mark or target site (does not foreclose S8); `service_state` loses `desired` and `operator_stopped_epoch`; `OperatorStart`, `ClearServiceHold`, `SetServiceDesired` are removed (S7a); `ListServices` takes `includeRemoved`; `EnsureService` and `RemoveService` semantics fixed (site change refused); `RecordServiceRestart` is one transaction with fixed semantics; `store.go:376` is scoped to computers.
- **I0.10** R7 changed; new row R13 (the supervisor's list).
- **I0.11** The `ServiceEndpoint` methods take the placement epoch explicitly; exact `HostController` signatures; `ServiceRefusal`.
- **I0.13** Fixtures and `Digest` tests added.
- **I0.14 (new)** The state machine: phase x liveness x floor x request for the four routes, including the idempotent repeats and the exact F8 and crash-before-boot sequences.
- I0.12 (the catalog) is unchanged.

**S0 (digest):** the exclusion list is now `nix/services/`, **`nix/service-guest.nix`**, `nix/service-images.nix`, `nix/choir-site.nix`, `nix/choir-site-seam.nix`, `nix/choir-site-pins.nix`, `nix/site-tunnel-rules.sh` (the plan creates no other new `nix/` file: the network unit is **copied** into `service-guest.nix`, not extracted from `autoputer-vm.nix`, so no guest file is edited). The closure check is `nix why-depends --derivation` from the guest toplevel (not a grep). S0's tests assert the guest digest and the classifier flags only; they make no claim about any host evaluation.

**Other stations (for the lanes that start later):** S2a gains the home-role start guard (I0.7.9); S2b implements I0.14; S4's host test claim is corrected (the guest derivations and `flake.nix` are unchanged, the host is expected to change); S5a1 and S5a2 follow I0.9, I0.7.3 and I0.7.10; S5b removes the guard.

## Summary

1. The old design still holds in its launch discipline (F4 to F7), its nix-declared catalog, its digest exclusion and its no-marker rule. What the two-host system changes is **where the lifecycle lives**. A site has no registry, no reaper, no admission, no pressure machinery and no database (`cmd/vmctl/site_mode.go:70-147`); it has one generic controller keyed by an opaque id and an epoch (`internal/vmctl/host_ops.go`, `HostController`) behind signed instructions. A second registry file (`services.json`) has nowhere to live on a site, and on home it would duplicate state the placement table and the host controller already keep.
2. **Recommendation: the cut, with C's launch discipline.** One record kind: a placement row (a new `kind` column, tied to the id by a database CHECK) plus a launch spec carried inside the signed instruction. Shared: placements and their compare-and-swap, the instruction signer and verifier, the site client, `HostController` internals (gate, floors, record, re-adoption, proven-down), the manager's boot mechanics, the release-directory shape. **Amended after review:** services get their own small route family `/internal/site/service/*` (four routes in slice 1) whose operations are signed names, so the kind is the signed operation, not a field and not a branch inside a computer handler; every computer route refuses a service id and the reverse, from one default-deny table.
3. Estimated new red code: about 2,100 lines of Go (against about 3,400 for C as written; these are my estimates, not measurements), 8 new security-relevant paths (against 11).
4. **Slice 1 is cut down** (after review): no secrets, no reach beyond default-nothing, no operator route family, no mover, no `kept` persistence, no hot reload, no service on a home host. It has a site-owned ceiling file and a static per-site budget, a service OOM score, and a proof that re-asserts negative reach after every restart.
5. **U8 is answered: yes, a service image can be built with no edit to `flake.nix`** (pure eval, appendix A). That removes the one-time refresh of every computer that option A of D1 cost; D1 default flips to option B.
6. **Slice 1 is 8 red landings, 4 yellow or green landings and one pre-build test (U1-first)**: about 181 builder-hours, about 78 on the critical path, and about 12 working days of landings if one finishes a day (section "Schedule, honestly").
7. Node A is about to become home. On a home host a guest cannot reach the platform's public address (`internal/vmmanager/guest_egress.go:94`) and home's reaper kills any VM no ownership names (`internal/vmctl/host_capacity.go:170`). **A fence in code, in slice 1 (revision 3):** a controller whose role is home refuses to start while any `service-*` state directory, live process or service record exists (I0.7.9, S2a); S5b removes the refusal after the reaper skip, the start order and the backup guard. Node A stays a site until S6 passes, and a flip needs the services stopped first.

## Review, 2026-12-06

Two seats read the first version (seat 1 a Gemini-class reviewer, seat 2 DeepSeek v4.1 flash through OMP); both said CHANGE FIRST: the cut is right, the plan needed amendments. Each claim was checked against the code (a fresh export of `origin/main`) before it was adopted. "Adopted" means the plan changed as the seat asked or in a way that meets the sequence it described; "rejected" gives the code fact that refutes the claim, or the reason the proposed fix is not the one taken.

### Seat 1, MUST CHANGE

| # | Claim | Verdict |
|---|---|---|
| 1 | Cross-kind leak: `Kind == ""` means computer, shared routes accept both, `bind` only runs on start, `siteVMRecord` has no kind, `placements` has no constraint | **Adopted, with a different fix for the routes.** Database CHECK tying kind to the id's form, `Kind` persisted in the site record and the launch record, default-deny table, every reader enumerated (section "I0", "Every reader of placements"). Not taken: the kind field. Code fact: `Verify` already refuses an instruction whose signed `Op` differs from the route's (`site_instruction.go:172`), so a service route family with signed `service_*` operations is total without a field, and no computer handler is edited. Partly wrong as stated: `bind` is not start-only; every site route that touches a VM funnels through it (`Touch` `host_ops.go:327`, `op` `:343`, `Start` `:930`); only `preflight` touches none. |
| 2 | A site has no admission or OOM priority; `preflight` reserves nothing | **Adopted** (a static per-site budget, reserved under the host controller's lock, and a service OOM score on sites, both in slice 1). Code: `preflight` reads free disk and `MemAvailable` once and reserves nothing (`site_mode.go:269-300`); a site sets no OOM score (`host_capacity.go:133-139` is home only). |
| 3 | Firewall: IPv6 unfiltered; global chain order; `dns:false` plus port 53; `reconcileAtStart` cannot tell service taps; INPUT accept order | **Adopted in part.** (a) IPv6: **rejected**: every `vm-*` tap already has an `ip6tables` mangle PREROUTING DROP (`guest_egress.go:113-118`, installed at `:175-180`, "IPv6 is part of the floor"); the plan now requires a test that a service tap is covered, no new code. (b) Chain order: **rejected**: both egress chains only RETURN or DROP (there is no ACCEPT target in `guest_egress.go`), so neither order can widen what the other leaves; the plan requires a test. (c) `dns:false` with port 53, and INPUT accept order: moot in slice 1 (no classes, no host ports); written as validation rules and tests for S7. (d) `reconcileAtStart`: **adopted**: skip rule by directory name `service-*` or a service launch record, missing record fails closed (no ACCEPT); every rebuild point enumerated (section S3b). |
| 4 | Signed launch spec gaps: secret path traversal; image not bound to the service name; `BootEpoch` unfenced; `ServiceConfig` comments contradict its fields | **Adopted** for traversal (secrets leave slice 1; later the site's own nix names the files), for the name binding (a `service.json` in the release, checked at start), for the `ServiceConfig` contradiction (the manager takes an image id and resolves the path itself), for `Launch.VMID` (dropped; derived) and for `spec.Site == instruction.Site`. **BootEpoch: rejected as stated**: the manager reserves boot epochs durably and refuses a stale one (`manager.go:935-1003`, `consumeBootEpoch`), `HostController.Start` refuses a boot epoch other than the one named (`bootEpochHeld`, `site_mode.go:555-560`, `host_ops.go:900-1000`), and `EndpointStatus` already carries `BootEpoch` and `StartedAtMove` (`host_types.go:57-58`). **A real gap the seat did not name was found while checking**: a second start at the same epochs returns success without comparing what it asked for (`host_ops.go:943`), so a changed image or reach would be silently "already started". Adopted: a `LaunchDigest` is recorded and a mismatch is a typed 409. |
| 5 | Node A becoming home: S5b excluded; reaper; backup; `platform_api` endpoint; U5 | **Adopted.** Precondition: no service runs on a home host until S5b (with the reaper skip, started before the first reconcile, and the backup guard) has landed; Node A stays a site until S6 passes. `platform_api` stays with S7 behind U5; the guest endpoint passed to the forwarder is designed there, not in slice 1. |
| 6 | Crash-loop counter and operator stop are in memory or site-side only | **Adopted.** Durable at home: a `service_state` table (section "I0"). Slice 1 has no operator route; the declared stop is `desired: "stopped"` in the catalog (a commit). |
| 7 | Proof omits reach after restart and the hold | **Adopted** (section "Deployed proof"). |

### Seat 1, SHOULD CHANGE and CUT

All five CUTs **adopted** (no `S3b` classes, no secrets disk, no quiesce/restore/supersede/image for services, no `kept`/resize logic beyond a refusal of any change in `DiskGiB`, no hot reload and no `platform_api` in slice 1). SHOULD 1 (freeze contracts), 2 (U8 and D4 first), 3 (split S3a and S5a), 5 (honest schedule) **adopted**. SHOULD 4 (purge path for a removed entry): **adopted as a rule, not a feature**: removal stops and never deletes; deleting a disk is an operator act on the host, not built here. SHOULD 6: bounds on `GuestPort` **adopted**; the worry that host ports 8083-8089 are exposed on sites is **rejected**: those are per-tap rules a service tap does not get in slice 1 (no `host_ports`).

### Seat 2, MUST CHANGE

| # | Claim | Verdict |
|---|---|---|
| 1 | Kind is a convention; make it a CHECK; enumerate readers with a test each; default-deny route table; total by type | **Adopted** in full (I0). On "a separate route family costs about 400 lines": with image routes deferred, the family is four handlers; chosen (see seat 1, 1). The home-side readers are fixed by the CHECK and the guards whichever route design is used. |
| 2 | One id, a derived VM id; no route takes a caller's VM id unchecked; test all routes | **Adopted** (`CheckPrincipalVM`, called in `bind`, the single funnel; a test over every registered route with a mismatched pair). |
| 3 | Secrets and purpose must be site-owned ceilings | **Adopted**: secrets leave slice 1; the site's own nix declares per service the ceilings (vcpu, memory, disk, reach, later the secret names) and the instruction selects within them; the image is bound to the name. |
| 4 | Reach: IPv6; `host_ports` is a privilege (DNAT to loopback); enumerate rebuild points; site caps sizes | **IPv6 rejected** (already denied, see seat 1, 3). `host_ports` and every class **adopted as cut** from slice 1. The loopback-privilege sequence is **refuted by the code**: the DNAT rewrites only the destination, the source stays the guest's address, which is why the host services bind a guest by it (`internal/vmctl/guest_reach.go:66-70`, "remote_addr post-DNAT carries that IP verbatim"); still U5 for S7. Rebuild points enumerated; the site caps sizes from its own ceiling file. |
| 5 | The site has no admission | **Adopted** (see seat 1, 2). |
| 6 | Status lacks boot epoch and stop floor; restart epoch contradicts the floor | **Partly rejected, partly adopted.** `EndpointStatus` already has `BootEpoch`, `StartedAtMove` and, on a site, `StoppedAt` (`host_types.go`, `site_mode.go:251-267`); added `ObeyedEpoch`, `RunningImage`, `Kind`, `LaunchDigest`. The contradiction is real and **resolved in I0**: a planned restart leaves no floor and restarts at the same placement epoch with a higher boot epoch (the existing `StopForRestart` rule, `host_ops.go:680-740`); an operator stop leaves a floor and only an operator start, by a placement epoch bump written by home, ends it. A catalog reload never bumps. |
| 7 | The proof omits the one-time floor move and the hold | **Adopted.** Under option B (now default) there is no floor move; step 0 records that no computer is refreshed (and the refresh, if option A is ever taken). |
| 8 | S2 bundles the fence with a new boot path | **Adopted**: S2a (fence, no boot), S2b (start). |
| 9 | Node A becoming home is not gated | **Adopted** (precondition). |
| 10 | Catalog, stop and removal semantics not frozen | **Adopted** (I0, "Semantics frozen"). |

### Seat 2, SHOULD CHANGE and CUT

SHOULD 1, 2, 3, 4, 6, 7, 8, 9 **adopted** (the fake endpoint and launch record frozen; `needs` removed from slice 1; the reach is a struct persisted as JSON; bounds; closure check for S0; the health responder answers 200 only while the workload unit is active; the contingency if U1 fails; `Site` compared, then dropped from the spec). SHOULD 5 (confirm the id is the full hash): **checked, the concern does not apply**: the first 32 characters of a store path's basename are the whole nix base-32 hash (`releaseIDPattern`, `guest_release.go:43`), not a prefix of a longer one. All CUTs **adopted**, including no operator route family and no service on a home host in slice 1.

### Round 2 (seat 2 re-read the amended plan; revision 3)

Twelve MUST CHANGE and seven SHOULD CHANGE; seat 2 accepted four of the five round-1 rejections and asked for the IPv6 one to be shown. Each is checked against the code.

| # | Claim | Verdict |
|---|---|---|
| 1 | F8 recovery contradicts the stop floor | **Adopted.** Recovery uses `service_restart` (valid for `starting`, `running` and floor-free `stopped`, leaves no floor), then `service_start{Restart}`; I0.7.1, I0.14, S5a2 text corrected; the exact sequence is an S2b test. |
| 2 | A same-digest repeat can certify a failed start | **Adopted.** Success only when record, tracked process, boot epoch and digest all agree; an unproven `starting` is `starting`/`restart_required`, never success (I0.14). |
| 3 | The site-to-home transition is process text | **Adopted, the smaller option**: a home-role controller refuses to start while any service directory, process or record exists (I0.7.9, S2a); S5b removes it. |
| 4 | The image is not a site-owned ceiling | **Adopted**: `ServiceCeiling.Image`, `image_not_current`, `CeilingImage` in status; skew during a deploy is a wait, not a crash (I0.6, I0.7.10). |
| 5 | The budget has no MemAvailable floor; release on failure unspecified | **Adopted** (I0.6 `min_free_mem_mib`, I0.7.8, one test per failure path). |
| 6 | Tombstones are startable | **Adopted** (`ListServices(includeRemoved)`, I0.7.3, I0.10 R13). |
| 7 | S0 misses `service-guest.nix`; the host-eval test is false | **Adopted** (S0 list; S4's claim corrected: guest derivations and `flake.nix` unchanged, host changes). |
| 8 | I0 is not yet closed (ten sub-items) | **Adopted** for (i) to (x): bodies, tags and fixtures, `BootEpoch`, `RunningImage` vs `LaunchRelease`, the table equals the registered set, the empty kind, `ReplacesBootEpoch`, signatures, `RecordServiceRestart`, `Digest` and units. |
| 9 | `CheckPrincipalVM` does not tie a computer id to its VM id | **Adopted as a narrowing, not a fix**: code fact (C30): only home's signature and first-bind do. The claim is withdrawn; a service's VM id is derived; deriving a computer's would edit the computer path and is not proposed. |
| 10 | The IPv6 rejection assumes the tap name | **Shown, rejection stands**: `tapNameForVMID` yields `vm-` + 12 characters for any VM id (quoted in I0.1 and C28); the contract now freezes it and S3b tests it for names of length 2 and 31. |
| 11 | The CHECK forecloses the mover | **Adopted**: the CHECK no longer mentions a service's state, stuck mark or target; `store.go:376` is scoped to computers. |
| 12 | Site change and re-add undefined | **Adopted**: a site change and a re-add at another site are `ErrSiteChangeRefused` while a row (even a tombstone) exists; `service_state` carries across a same-site re-add (I0.9). |

SHOULD CHANGE: 1 (cut unused API) **adopted**: `OperatorStart`, `ClearServiceHold`, `SetServiceDesired`, `operator_stopped_epoch`, `ServiceCeiling.Reach` and the S7 validation text are out of I0 (the validation text stays in section (d) for S7). 2 (stop/restart idempotence) **adopted** (I0.14). 3 (two `desired` authorities) **adopted** (the catalog only). 4 (`RunningImage` vs `LaunchRelease`) **adopted**. 5 (chain name too long) **rejected**: the tap name is a fixed 15 characters, so `CHOIR-SVC-<tap>` is 25 characters whatever the service name. 6 (trust in "holds the image") **adopted** as a stated assumption (I0.6). 7 (site retention cannot see the catalog) **adopted**: the site keeps the ids its own ceiling file names, the id of each running service's launch record, and the previous ceiling id per service (S4).

### What the two seats did not agree on

Seat 1 would keep an `S3b` rule compiler out of slice 1 only; seat 2 also wanted the status fields and a closure check. Both adopted. Nothing they said conflicted.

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
| C28 | (new) IPv6 from a guest tap is denied, and a service tap is a `vm-*` tap | true | `internal/vmmanager/guest_egress.go:113-118` (`guestIPv6DropSpec`, `-i vm-+ -j DROP` in `ip6tables` mangle PREROUTING), installed by `ensure` at `:175-180`. `tapNameForVMID` (`manager.go:4044-4052`) is `"vm-" + lower(base32(sha256(vmID))[:12])` for any VM id, so `service-<name>` gives `vm-` + 12 characters, matching `vm-+` (`hostfirewall.go:70`) and `currentTapNamePattern` (`:75`). A test, not new code (S3b). |
| C29 | (new) Both egress chains only RETURN or DROP | true | `guest_egress.go:87-105`: no ACCEPT target. A per-service chain placed before or after the global one can only narrow. |
| C30 | (new) Every site route that touches a VM funnels through `HostController.bind`; what ties a computer id to a VM id is only home's signature plus first-bind | true, **narrowed** | `Touch` (`host_ops.go:327-334`), `op` (`:343-353`), `Start` (`:930`). `preflight` (`site_mode.go:269`) touches none. `bind` is first-binder-wins per VM id, durable in `siteState.Bound` (`:366-380`); the VM id arrives in a body or query the verifier covers by body hash and request URI (`site_instruction.go:84-87,164-170`). Nothing else ties id `A` to VM id `B`: only home's signature authorizes the pair, then first use. For a service the VM id is derived and compared (I0.1); for a computer it is not, and the plan no longer says it is. |
| C31 | (new) A repeat start at the same epochs is "already started" whatever it asked for | true | `host_ops.go:943`. Needs a launch digest for services (S2b). |

## Two-host answers

### (a) The site's instruction set, and the smallest addition

Today: a site serves `/health` and sixteen instructed routes (`internal/vmctl/site_mode.go:170-196`): `status`, `preflight`, `quiesce`, `checksum`, `image/read`, `image/read-live`, `image/digests`, `image/write-blocks`, `image/received`, `image/write`, `image/finish`, `start`, `stop`, `stop-for-restart`, `supersede`, `restore`; plus the signed browser forward (not an instruction). Every one goes through `handle` (`:200-228`): method, signature, window, body hash, site, **operation** (`site_instruction.go:172`, a signed `Op` that differs from the route's is a 403), nonce, the stale-epoch refusal. The principal is `SiteInstruction.ComputerID`, an opaque string, and the epoch is `PlacementEpoch` (`site_instruction.go:52-65`).

Can a service reuse the computer instructions with a different principal? **Mechanically yes for most; the amended answer is: do not, in slice 1.** Twelve of the sixteen handlers are generic over (vm id, id, epoch) (`checksum`, the seven `image/*`, `stop`, `supersede`, `restore`, the stop half of `quiesce`; `host_ops.go:589-896`). Four are computer-specific (`start` demands both credentials, `site_mode.go:545`; `quiesce`/`stop-for-restart` call the computer guest's marker, `host_ops.go:607-620,690-725`; `status` reports the computer ring's `LaunchRelease`, `site_mode.go:251-267`; `preflight` checks the computer release, `:292`). The first version of this plan added a `kind` field and kind branches in those handlers. **That is withdrawn**: it edits three handlers that guard computers and makes "no kind" mean computer, a fail-open default.

**The smallest addition, amended:**

1. A separate family, `/internal/site/service/{start,status,stop,restart}` (four routes), with signed operations `service_start`, `service_status`, `service_stop`, `service_restart`. Because the verifier already refuses a signed `Op` other than the route's, a computer instruction can never be accepted by a service route and a service one never by a computer route: the kind is the signed operation, nothing is added to `SiteInstruction`.
2. One default-deny table, `siteOpKind` (operation to kind, in I0), consulted by `handle` before the handler; an operation not in it is a 403. The principal's form is checked against it: a service operation needs a `service:<name>` id, a computer operation refuses one. A test walks every pattern the site registers and fails if one is missing from the table or the table lists one that is not registered.
3. Four new `HostController` methods (`StartService`, `StatusService`, `StopService`, `RestartService`) that share `gate`, `bind`, `raise`, `markStopped`, `stopVM`, `provenDown` and the record with the computer methods, and share none of the computer methods' marker, credential or image logic.
4. `HostController.bind` calls `CheckPrincipalVM(id, vmID)`: **the one function that maps an id to a VM id.** A service's VM id is `service-<name>`, derived, never read from a request; a computer id may not begin `service:` and a computer's VM id may not begin `service-`. Because every route that touches a VM goes through `bind` (C30), no route accepts a caller-supplied VM id unchecked.
5. Image routes, `quiesce`, `restore`, `supersede` and `checksum` are **not registered for services** in slice 1 (they return a typed refusal `wrong_kind` from the table's default) and arrive with S8 as `service_*` operations beside the existing handlers.

The cost of the choice: about 150 lines for four handlers instead of eight lines for a field. The gain: the computer handlers, `Start`, `Stop` and the image store are byte for byte unchanged, and the total-ness of the fence is a property of one table and one function, not of each handler.

If a reviewer finds a route that computes on `ComputerID` before `handle` can refuse it, that is a bug in `handle`'s ordering and S2a's tests are written to find it (test 8 of S2a).

### (b) The catalog: a file per host, or home's database?

**Recommendation: the catalog is a read-only JSON file written by nix on home only; the placement row is the database's; a site holds no catalog.**

- Source of the declaration: a commit on main, through CI and the deploy gate (the old design's rule; a create API would be a second authority, and home's database is writable by home's vmctl only). Home's host module renders `services.<name>` into a file at a path home's vmctl reads at start (`VMCTL_SERVICE_CATALOG`). Sites carry no copy: a site "holds no authority" and starts only on home's instruction (`site_mode.go:21-45`), so the launch spec travels in the signed body (the body hash is signed, `site_instruction.go:84-87`).
- Who writes a service's placement: home's vmctl, the one writer of `placements` (`internal/placement/store.go:1-8`), from the catalog's `site` field, at start and on a catalog reload, with `Ensure(kind=service)`. An unplaced or unplaceable entry runs nowhere and says why.
- Operator stop beats catalog, and a reload never bumps an epoch: the stop floor a site records (`host_ops.go:570-587`) is what the supervisor reads, as the computer watcher reads it (`site_watch.go:~190`). The operator's stop and the crash-loop hold are also **durable at home** (`service_state`, I0.9), so a vmctl restart (every services change restarts home's vmctl, C18) cannot clear them. Slice 1 has no operator route; its declared stop is `desired: "stopped"` in the catalog.
- How a site learns the image, and whether it can check it: the catalog names the image by its release id (the whole 32-character nix hash of the image's store path, the same name a computer release has). The site's own system, built from the same commit, materializes the image under the same id in its own **service release directory** during activation; the instruction names the id and the site refuses with a typed 409 unless `releaseByID`-style loading of that id succeeds (all files regular, `release.json` valid; `guest_release.go:128-190`). That is the same check a computer release gets (`HasRelease`, `site_mode.go:94-97`, `:549-552`), keyed on the directory, not on "current". Home waits and retries while the site is behind its deploy (as `ErrSiteLacksRelease` does for computers). The id is not a content hash of the bytes; it is the nix input hash, which both hosts compute from the same commit. Hashing the 1 to 3 GiB store disk on every start is not proposed. **The id proves the site holds the bytes, not their purpose**, so the image is also bound to the service name (`service.json`, section (c)), and the site's own ceiling file (I0.6) bounds what any signed spec may ask.
- Why not home's database as the catalog: it would need a write API (an authority a commit does not have), would hold launch specs that must change atomically with the image id the same commit builds, and has no review trail.


### (c) The image

Today's guest image is `mkGuestImage` over `nixosConfigurations.go-choir-autoputer-vm` (`flake.nix:816-847`, `:974`), which is built by `mkGuestVmWith` (`:542-559`) from `microvm.nixosModules.microvm`, `nix/autoputer-vm.nix` and the Choir kernel module. `mkGuestImage` is generic over any `vmConfig` that has a kernel, `microvm.bootDisk`, an initrd, `microvm.storeDisk`, `microvm.kernelParams` and the manifest `environment.etc."choir-guest-image-manifest"`.

Smallest way to build another image with the same shape:

- `nix/service-guest.nix`: a small base module (microvm settings copied from `autoputer-vm.nix:340-393`: `hypervisor = "firecracker"`, `interfaces = []`, `volumes` = the data image at `/mnt/persistent`, `storeOnDisk`, `erofs`, `shares = []`), the ip-from-kernel-cmdline unit (`autoputer-vm.nix:407-480`: **copied**, not extracted: extracting it would edit a guest file and move the guest digest), a health responder on `guest_port` (a systemd socket unit answering 200 while a named unit is active), the manifest file, and **no** credential-disk mount, no signers, no updater. `nix/services/<name>.nix` is a module a tenant writes.
- `nix/service-images.nix` (a function over the pinned inputs, appendix A): reads `builtins.readDir ./services` and returns one image per `<name>.nix`, so adding a tenant edits no file outside `nix/services/` and the catalog options. Each image is the directory `mkGuestImage` writes (`flake.nix:816-847`: `vmlinux`, `rootfs.ext4`, `initrd`, `storedisk.erofs`, `kernel-params`, `build.json`, `guest-image-manifest`, `release.json`) plus `service.json`, with a **fixed** `release.json` (no commit stamp, no floor digest of the autoputer guest).
- Where it lives so that changing it never refreshes computers (F17): `nix/services/` plus the new base, excluded in `scripts/guest-content-digest:63` and classified host-only. **Prerequisite in the same station as the first edit under `nix/`:** add `nix/choir-site.nix`, `nix/choir-site-seam.nix`, `nix/choir-site-pins.nix`, `nix/site-tunnel-rules.sh` to the same exclusion, after proving by a **closure check, not a grep** that no guest closure reads them (`nix build` of the guest toplevel, `nix why-depends --derivation` from it to a `.drv` whose source is one of those files, empty); a dynamic import is invisible to grep.
- **No edit to `flake.nix` is needed (U8, answered: yes, appendix A).** `flake.nix` is on the guest floor, so an edit would move `floor_digest` in every computer's release (a refresh at the deploy and a cold boot at the next wake of a hibernated computer). Instead the service images are built **inside the host module** from the inputs `flake.lock` pins, read from the lock file the way `nix/choir-site-pins.nix` already reads it (`:35-37`): `builtins.fetchTree` with the locked `rev` and `narHash` of `nixpkgs`, `nixpkgs-kernel` and `microvm`. A pure evaluation of a plain NixOS guest with `microvm.nixosModules.microvm`, the pinned 6.18.57 kernel and the same `bootDisk`, `storeDisk` and `initrd` attributes `mkGuestImage` copies (`flake.nix:816-847`) succeeds with no flake involved (appendix A). **Determinism rule that follows:** the image's final `runCommand` must use the *pinned* nixpkgs, not the host's `pkgs` (Node A's own nixpkgs may differ from Node B's), or the same commit gives two release ids and "the site holds the image" fails. The image carries no commit stamp (`release.json` for a service has fixed fields), so an unrelated commit does not change a service's id. Default D1: option B. Option A (edit the flake) stays available and its cost is recorded in the proof if taken.
- The image is **bound to the service name**: the builder writes `service.json` (`{"schema":1,"name":"<name>"}`) beside `release.json`; `StartService` loads the release and refuses (`image_name_mismatch`) unless it names `Launch.Name`, and refuses a computer release (no `service.json`, `image_not_a_service`). The id proves the site holds the bytes; the name proves the purpose.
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

Whether this boots on Node A's kernel and jailer is the first unknown; it is **station U1F**, run before S4 is built on it.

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


**Slice 1 scoping of all of the above (both seats):** none of the classes is built in slice 1. Slice 1's tap is default-nothing: the per-tap chain ends in DROP with only ESTABLISHED,RELATED returned, no forward ACCEPT, no INPUT accepts, no DNAT except the host-to-guest health port, the anti-spoof drop kept, IPv6 already denied for every `vm-*` tap (C28). The rule compiler for `dns`, `public_tcp`, `public_udp` and `host_ports`, the `platform_api` macro, and the proof that a bearer key from a tap address is accepted (U5) return with S7. Validation rules for S7, written now so they are not forgotten: port 53 is refused in `public_tcp` and `public_udp` (`dns` is the one way to the resolver; the global chain returns UDP 53, `guest_egress.go:103`); `public_udp` is the global chain's UDP 53 and 123 at most, so any other port is refused until the global chain is extended deliberately; an INPUT accept for a host port is installed only after the anti-spoof drop and bound to the guest's source address; the per-service chain and its jump are removed on stop and on a failed start; every place that can rebuild or reinstall a tap (`ensureTap` `hostfirewall.go:565`, `reconcileAtStart` `:667`, `reconcileTapIsolation` `manager.go:4023`, `ensureGuestEgressPolicy`, a firewall rebuild, reattach `manager.go:1654-1655`) reads the launch record and fails closed.

### (e) Secrets: a host-placed read-only file into a guest

**Out of slice 1** (both seats): the probe has no secret, and a secret path or name that arrives from home is a path the site's root manager would read.

What exists for computers: the credential disk, an 8 MiB ext4 image labelled `CHOIR_CRED`, built by `createCredentialDisk` (`manager.go:3334-3415`) from files staged mode 0400, root-owned, checked by `Lstat`, attached as a drive (`manager.go:2116`) and mounted by the guest read-only (`autoputer-vm.nix:398-404`). `extraFiles` already carries named files. Virtiofs is not available under Firecracker.

What returns with the worker (S7), as a site-owned ceiling: the **site's own nix** declares, per service, the secret names and the host files (single path component, under `/var/lib/go-choir/service-secrets/<service>/`, root 0400, opened with no symlink following and `Lstat` checked); the signed spec carries only **logical names**, a subset of the declared set, and a name outside it is refused. Never a path or a class from the instruction. A variant of the disk builder that works from files alone (the current one refuses with neither envelope nor token, `:3335-3337`), the drive attached read-only. The bytes never pass through home, the catalog or a log. A move needs the file already on the target (the vault is not designed).

### (f) Health, restart, crash loop, hold: what is reusable as is

| Machinery | Reusable? |
|---|---|
| Health probe and boot-ready wait (`manager.go:3066-3200`), the manager's health loop (`:4077`) | yes, unchanged |
| Process identity, PID file, adoption by cmdline (`manager.go:1590-1665`, `:2851-2945`) | yes (the reattach config and tap policy change, C7) |
| Gate, floors, record, re-adoption after a controller restart (`host_ops.go:186-244`, `:915-1074`) | yes, through `StartService` |
| Operator stop with a floor, and "down by instruction is not dead" | yes (`host_ops.go:644-680`, `site_watch.go:~190`) |
| Restart-in-place without a floor | yes with the marker skipped (`host_ops.go:680-740`) |
| Crash loop hold, boot claim, wedge watchdog, idle sweep, ring walk, deploy refresh, pressure | no: all keyed on `VMOwnership` (`crash_loop.go:112`, `boot_claim.go`, `wedge.go:56`). Replace by the watcher's rule: down on two looks in a row, at most 3 restarts an hour, then stop and alarm (`site_watch.go:225-250`), **with the counter and the hold kept in home's database** (`service_state`), not in memory (the watcher's are in memory, `:60-67`, which a services deploy would clear by restarting home's vmctl). That is about 150 lines in a new `ServiceSupervisor` that mirrors the watcher; **it is not the watcher** (the watcher needs a registry computer for every row, `:159`). |
| Planned-restart marker | no (computer guest only); a planned restart of a service is a graceful guest stop request then the stop, with no marker (new, small; the old design's F-rule: a crash restart and a planned restart both resume nothing) |

### (g) Moves between sites

The image routes on a site take a VM id, an opaque id and an epoch, and verify by checksum on arrival (`site_mode.go:170-196`, `host_ops.go:753-896`, `move_image_store.go`). A service's `data.img` therefore moves **byte for byte unchanged** under a service placement id, by the same routes: hold (`quiesce`, no marker), checksum, copy, finish, start on the target, supersede. The driver is the problem: `Mover` (`cold_move.go:234`, about 2,000 lines) needs `Tape.Head` (`:1256`, `:1419`, `:1683`), `Fence` (`:642`, `:1137`, `:1292`), `Minter` (`:1582-1595`, `:1891-1906`), a registry `Computer` (`:533`) and a guest bind (`:1927`); all four are absent for a service. The fences a computer has (corpusd head CAS, key escrow, gateway token) have no counterpart because a service has no tape, key or token; the **host controller's floors and the placement epoch are the whole fence** (a site refuses an instruction at an epoch at or below its floor or behind what it obeyed, `host_ops.go:424-434`, `site_mode.go:218-224`). So: yes for the routes and the fences that matter, no for the driver. A `ServiceMover` of about 300 lines reusing `copyImage`/warm copy by extracting them from `moveRun` (`cold_move.go:1436-1545`, `cold_move_warm.go`) is station S8, off the critical path. Interim: a `cache` service moves by re-placement (stop, placement CAS, start; its disk is rebuilt).


## The simpler cut weighed

**The cut:** "a service is a computer-shaped placement with a different launch profile". One kind of record, the placement row (with `kind`), plus a launch spec.

**What is shared by construction** (nothing to build): the placement table, its epochs and compare-and-swap; the instruction signer and verifier with nonces, validity window, site binding and `NotBefore`; the site client's transport; `HostController` (gate, floors, per-VM record, re-adoption, proven-down, image hold and verify); the sixteen computer site routes (untouched); the manager's boot mechanics (state directory, tap, jailer, Firecracker config, health wait, PID); the release-directory shape and the materialize script; the nightly image routes for moves.

**What is absent for a service** (nothing to add, and the old design's argument against option A does not apply): ownership row, tape, envelope, route authority, autoputer guest, ring walk, idle sweep, deploy refresh, account deletion, crash-loop and boot-claim records, `services.json`, its loader and its state machine. The old design rejected "a computer with no person" because the **computer path** drags those along. The cut does not use the computer path: it uses the layer beneath it (the host controller and the site routes), which the multi-host work built to be keyed by an opaque id.

**Functions that take a "what to launch" parameter** (the new seam, all small):

| Function | Change |
|---|---|
| `SiteController.handle` (`site_mode.go:200`) | consults the default-deny `siteOpKind` table before any handler; checks the id's form against the operation's kind. **No field is added to `SiteInstruction`** (the signed `Op` is the kind, `site_instruction.go:172`). |
| four new service routes (`site_mode.go:170`) | `service_start`, `service_status`, `service_stop`, `service_restart`; the computer handlers are untouched. |
| `HostController.StartService` (new beside `Start`, `host_ops.go:915`) | takes a `ServiceStartSpec`; first boot needs no image; reuses gate, floor, raise, record. |
| `HostController.StopService`, `RestartService` (new beside `Stop`, `StopForRestart`, `host_ops.go:644,680`) | their own methods, no marker; the computer methods are not branched. |
| `HostController.bind` (`:366`) | calls `CheckPrincipalVM`: the one id-to-VM check. |
| `HostController.Status`, `EndpointStatus` (`:518`, `host_types.go`) | `Kind`, `ObeyedEpoch`, `RunningImage`, `LaunchDigest` (for both kinds). |
| `vmmanager.VMConfig` / `bootVM` / `buildFirecrackerConfig` / `applyLaunchDefaults` (`manager.go:1005,2068,1318`) | a `Service *ServiceConfig` branch: required fields, no defaults, no token, no credential disk, own kernel arguments, blank sized data image, secrets disk, jailer required, OOM score, launch record with policy. |
| `ReattachVMWithConfig` / `reattachConfig` / `reconcileTapIsolation` (`manager.go:1590`, `guest_release.go:359`, `manager.go:4023`) | read the service policy from the launch record. |
| `hostNet.reconcileAtStart` (`hostfirewall.go:667`) | skip service taps. |
| `Store.List`, `Ensure` and every computer mutator (`placement/store.go:883,908,959-1307`) | `kind` column with a CHECK tying it to the id's form; `List` returns computers only; `guardComputer` first in each mutator; `ListServices`, `EnsureService`, `RemoveService`. |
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
| F8 open boot claim adopted; second interrupted start boots again | the record's `starting` phase is left unproven and killed only by a signed stop (`host_ops.go:1054-1067`) | supervisor rule: stop, then start at a higher boot epoch (S5a2) |
| F9 crash loop not held | no | S5a2 (the watcher's bound, durable at home) |
| F10 pressure hibernates a computer while a service runs | there is no reclaim on a site | home only: S10 (when services and computers share home) |
| F11 start passes on unknown sample, under floors; disk | partly: site `preflight` reads disk and memory (`site_mode.go:269-300`) and refuses on error, but reserves nothing | S2b: `service_start` runs the checks and reserves a static per-site budget under `h.mu` (I0.6); home's registry admission is S10 |
| F12 store path collected under a running or pending image | no (release copies are by reflink, not roots) | S4 (service retention keeps running and catalog ids) |
| F13 bad `services.json` stops computers | there is no `services.json` | S5a1: a bad catalog row is skipped and reported, never fatal |
| F14 operator stop undone; removed entry deletes disk | the floor is durable in the host controller (`host_ops.go:570`) | S5a1 and S5a2: removal stops, never deletes |
| F15 subnet or disk exhaustion refused | `allocateHostPortLocked` errors (`manager.go:729`) fail the boot cleanly | typed mapping in S3a |
| F16 backup selects `service-*` | Node B names computers (`node-b.nix:183`) | script guard for an unnamed host (S5b); Node A unknown (U10) |
| F17 `nix/services/` moves a computer | no | S0 (digest exclusion plus the host-module files) |
| F18 disk shrink applied | no | S2b/S3a (slice 1: any change of `DiskGiB` against an existing image is refused; no resize) |
| F19 non-host caller reaches a service route | site routes need home's signature; home routes use `isInternalCaller` (`handlers.go:1430`) | S7a (the operator routes use it); slice 1 has none |

**Honest cost comparison**

| | C as written | The cut with C's launch discipline |
|---|---|---|
| New Go (estimate) | registry, loader, state machine ~900; boot, stop, crash, image move, routes ~1,200; admission and pressure order ~400; vmmanager path ~500; tap policy ~300; GC, backup ~150: **~3,400** | fence and four service routes ~350; `StartService` family and budget ~300; vmmanager path ~600; tap policy and launch record ~350; placement kind, CHECK, guards ~200; catalog, placer, supervisor ~350; home skip set (S5b) ~40: **~2,100** |
| New nix and scripts | ~600 | ~600 (same) |
| Security-relevant new paths | 11: registry loader, launch path, tap policy, admission, pressure stop order, host route family, reconcile ownership, reattach policy, secrets disk, GC roots, move driver | 8: the service route family with its default-deny table, the vmmanager launch path, the tap policy with reattach and start-up seeding, the site ceiling and budget, the catalog-to-placement writer, the home reconcile skip (S5b), the service release directory and its retention, the supervisor's durable hold (secrets, reach classes and the operator route family come back with S7 and make it 11 again, as for C) |
| Lines of existing red code *modified* | low: separate paths | **low, after amendment**: `HostController.bind` (one call), `SiteController.handle` (a table lookup), `placement/store.go` (a column, a CHECK, one guard in each computer mutator). The computer handlers, `Start`, `Stop` and the image store are untouched. |

The cut's real risk is the shared guards. The mitigation is structural, not procedural: the service methods are new functions; the fence is one table and one function in front of every route and every VM; computers' paths gain tests that prove a service instruction cannot reach them and the reverse (S2a). The old design's concern ("blank fields default to computers") is met by S3a's refusals either way.


## Recommendation

**The cut, with C's launch discipline** (a hybrid), as amended by review: one record kind (a placement with `kind`, tied to the id's form by a database CHECK); the host controller and the site's signed-instruction machinery reused underneath, a **separate four-route service family whose signed operation is the kind**, so the computer handlers are not edited; the old design's launch refusals (F4 to F7) and nix-declared catalog kept; secrets, reach classes, the operator route family, the mover, `kept` and hot reload out of slice 1; a site-owned ceiling file and a static per-site budget in slice 1; no `services.json`, no second registry.

- about 1,300 fewer lines of new red code and 3 fewer new security-relevant paths than C as written (estimates above);
- the machines the old design had to rebuild for a second host (floors and epochs, re-adoption, image routes later) already exist generically and are proven on real hosts (`docs/current-architecture.md` rows for the cold move, the restart in place, the watcher);
- the launch path and the tap policy are the same size either way: they are where the risk is, and they get two review seats and the security trailers;
- it satisfies "no special case": a service is placed, instructed, restarted and (later) moved by the machinery computers use, with less attached.

What would change my mind: S2a's test 8 (no route reads a principal before `handle` accepts the (operation, id) pair) failing in a way that cannot be fixed in `handle`'s ordering; then give services a distinct `HostController` instance with its own state file (about 400 more lines). The interfaces in I0 do not change.

## I0: the frozen contract

I0 is one landing (green and yellow: types, validation, the two tables, tests, no behavior). **As built (station I0, 2026-12-06):** the pure contract (ids, `CheckPrincipalVM`, launch and digest, the request bodies, refusals, the route table, the I0.14 state machine as data with `Decide`, ceiling and budget, catalog, the SQL text, the restart bound) is in the leaf package `internal/servicecontract` (standard library only, so `vmctl`, `vmmanager` and `placement` can all import it); `ServiceEndpoint`, `ServiceStatus`, `ServiceStore`, the fakes and the shared case table are in `internal/vmctl` (`service_*.go`); `ServiceConfig` and `ServiceLaunchRecord` are in `internal/vmmanager/service_contract.go`. The SQL is text in `internal/servicecontract/sql.go`, applied by nothing until S1. Where the names below say `vmctl.X` for a pure function, read `servicecontract.X`. **Revision 4 of the contract** (what changed and which station it affects): [service-vm-contract-changes-r4.md](service-vm-contract-changes-r4.md); where the two disagree, r4 is newer. **What I0 claims (revision 6):** types, ids, the launch digest, the refusal codes, the SQL, the routes, the state table and the ledger rule; NOT a proof of controller behavior. The fake endpoint is a stand-in only until S2b lands; S2b's acceptance is that the real site controller's service handlers, over a fake VM-manager seam with hooks (a boot held in flight, image creation fails, the process cannot be proven down, a crash at each write of the record), pass the same shared cases and the same random walks, plus the in-flight cases; after S2b, the home-side lanes test against that controller and the fake endpoint is deleted or becomes a thin wrapper. The r4 note lists the fake's branches that no case pins. Everything below is written to be handed to a builder as it stands. File names are proposals; the shapes and the rules are the contract. Later stations add fields only by an additive change that both home and a site take in one commit (the site's JSON decoder refuses unknown fields, as `decodeBody` does, `site_mode.go:241`).

### I0.1 Principal, VM id and kinds (`internal/vmctl/service_types.go`)

```go
package vmctl

import "regexp"

const (
	KindComputer = "computer"
	KindService  = "service"

	ServiceIDPrefix = "service:" // the canonical principal of a service: "service:<name>"
	ServiceVMPrefix = "service-" // its VM id and state directory: "service-<name>"
)

var (
	// serviceNameRE: 2 to 31 characters, so "service-"+name is at most 39,
	// inside the jailer's 64 (vmmanager.validJailerID) and one path element.
	serviceNameRE = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}$`)
	// releaseIDRE is vmmanager's releaseIDPattern: the 32-character nix store
	// hash (the whole hash, not a prefix), no path separator possible.
	releaseIDRE = regexp.MustCompile(`^[0-9a-df-np-sv-z]{32}$`)
)

// IsServiceID reports whether id has the form of a service principal. It is
// a form test only; ServiceName also validates the name.
func IsServiceID(id string) bool

// KindOfID is KindService for a service form, KindComputer otherwise. It is
// the ONLY place a kind is derived from an id.
func KindOfID(id string) string

// ServiceID returns "service:"+name, or an error if name is not serviceNameRE.
func ServiceID(name string) (string, error)

// ServiceName returns the name of a service id, or an error (wrong form or a
// name that is not serviceNameRE).
func ServiceName(id string) (string, error)

// ServiceVMID is THE derivation of a service's VM id and state directory from
// its name: "service-"+name. No other code builds this string.
func ServiceVMID(name string) (string, error)

// CheckPrincipalVM is the one id-to-VM check for a SERVICE, and a refusal of
// a service/computer collision for a computer. HostController.bind calls it
// before it binds or looks up anything (every route that touches a VM reaches
// bind: Touch, op, Start, StartService). It returns principal_vm_mismatch:
//   - id is a service form: vmID must equal ServiceVMID(ServiceName(id));
//   - id is not a service form: vmID must not begin "service-".
// What it does NOT do, and the plan no longer claims: it does not tie a
// computer id to ITS vm id. Today that tie is (a) home's signature over a body
// or query that names both (the verifier covers the body hash and the request
// URI, site_instruction.go:84-87,164-170) and (b) HostController.bind's
// first-binder-wins record (host_ops.go:366-380, durable in siteState.Bound).
// A service's VM id, by contrast, is derived and compared, never read as a
// free parameter. Test: a computer instruction pairing id A with computer VM
// id B is accepted if home signed it and no other id bound B first
// (documents the narrower claim); a service id with any other VM id is refused.
func CheckPrincipalVM(id, vmID string) error
```

**The tap derivation (checked, and frozen here).** `tapNameForVMID` (`internal/vmmanager/manager.go:4044-4052`) is `"vm-" + lower(base32(sha256(vmID))[:12])` for **any** VM id, so `service-<name>` yields `vm-` plus 12 characters: a 15-character name that matches `vm-+` (`guestIfaceWildcard`, `hostfirewall.go:70`) and `currentTapNamePattern` (`:75`), whatever the length of the name. The contract: **a service's tap name is `tapNameForVMID(ServiceVMID(name))` and nothing else**, so the existing `ip6tables` drop (`guest_egress.go:113-118`, `-i vm-+`) covers it. S3b adds a test that computes the tap name for service names of length 2 and 31, asserts it matches `vm-+` and `isOwnedTapName`, and asserts the `ip6tables` rule list holds the drop. The per-service chain is named `CHOIR-SVC-<tap>`: 10 + 15 = 25 characters, inside iptables' 28-character chain-name limit.

### I0.2 The launch spec, the start spec, bounds (`service_types.go`)

```go
const (
	MinServiceVCPU, MaxServiceVCPU       = 1, 8
	MinServiceMemMiB, MaxServiceMemMiB   = 128, 8192
	MinServiceDiskGiB, MaxServiceDiskGiB = 1, 256
	MinServiceGuestPort                  = 1024 // unprivileged; default 8085
	MaxServiceGuestPort                  = 65535
	ServiceVMMOverheadMiB                = 64   // charged to the budget beside MemMiB
)

// ServiceLaunch is what home asks a host to run. It is the catalog entry as
// home resolved it for one placement and is the body of a service start. It
// carries NO VM id (derived), NO path, NO secret, NO credential, NO site (the
// verified instruction names the site) and NO class of reach in slice 1.
type ServiceLaunch struct {
	Name      string       `json:"name"`       // serviceNameRE; the VM id and directory derive from it
	ImageID   string       `json:"image_id"`   // releaseIDRE; the site must hold it AND it must be built for Name
	VCPU      int          `json:"vcpu"`       // MinServiceVCPU..MaxServiceVCPU, and <= the site's ceiling
	MemMiB    int          `json:"mem_mib"`    // bounds above, and <= the site's ceiling
	DiskGiB   int          `json:"disk_gib"`   // bounds above, <= ceiling, and never below an existing image (disk_shrink)
	GuestPort int          `json:"guest_port"` // MinServiceGuestPort..MaxServiceGuestPort; /health answers here
	Reach     ServiceReach `json:"reach"`      // slice 1: must be the zero value
}

// ServiceReach names destination classes a service may reach. Slice 1: only
// the zero value is accepted anywhere (home's catalog validation, the site's
// StartService, the manager); a non-zero value is reach_not_supported. S7
// lifts that refusal and adds HostPorts (additive) after U5.
type ServiceReach struct {
	DNS       bool  `json:"dns,omitempty"`        // S7: resolver on the tap host address, UDP and TCP 53
	PublicTCP []int `json:"public_tcp,omitempty"` // S7: ports 1..65535 except 25, 465, 587 and 53; sorted, unique
	PublicUDP []int `json:"public_udp,omitempty"` // S7: ports except 53; sorted, unique
}

func (r ServiceReach) IsZero() bool

// Validate checks every field above (bounds, patterns, reach zero in slice 1; a
// ServiceStartSpec additionally needs BootEpoch > 0 and ReplacesBootEpoch > 0
// iff Restart)
// and returns a typed refusal (invalid_launch, reach_not_supported). It never
// touches the filesystem.
func (l ServiceLaunch) Validate() error

// Digest is the lowercase hex SHA-256 of the canonical JSON of the launch
// (declared field order; nil and empty reach lists are the same and are
// omitted; non-empty lists sorted and unique). HostController.StartService
// records it; a start at the same epochs with another digest is a typed 409
// launch_digest_mismatch (host_ops.go:943 today answers "already started"
// whatever was asked).
func (l ServiceLaunch) Digest() string

// ServiceStartSpec is the body of POST /internal/site/service/start. The
// instruction's ComputerID MUST be ServiceID(Launch.Name) and its
// PlacementEpoch is THE placement epoch of this request (the body carries none:
// one authority, the signed instruction; the first version's duplicate field
// is dropped).
type ServiceStartSpec struct {
	Launch    ServiceLaunch `json:"launch"`
	BootEpoch int64         `json:"boot_epoch"` // > 0; the site reserves it (ReserveBootEpoch); another held value is boot_epoch_held
	// Restart: the start half of a planned restart or of a recovery. Valid only
	// when the site's own record shows a boot at this placement epoch that is
	// proven down with no stop floor in force (the state machine, I0.14).
	Restart bool `json:"restart,omitempty"`
	// ReplacesBootEpoch is the boot being replaced: required (> 0) exactly when
	// Restart is true, and must equal the record's BootEpoch. It is the site's
	// evidence that the replaced boot is the one the supervisor stopped, not a
	// later one.
	ReplacesBootEpoch int64 `json:"replaces_boot_epoch,omitempty"`
}

// The other three request bodies (all strict-decoded; the instruction carries
// the id and the placement epoch, the body repeats the NAME and the site
// refuses any mismatch with the id, so a body cannot name another service):
type ServiceStopRequest struct {
	Name string `json:"name"`
}
type ServiceRestartRequest struct {
	Name      string `json:"name"`
	BootEpoch int64  `json:"boot_epoch"` // the one boot the stop is for, as StopForRestart's bootEpoch (host_ops.go:680)
}
// service_status is GET /internal/site/service/status?name=<name>; no body.
// The VM id is never a parameter of any service route.
```

Canonical JSON examples (each is a test fixture; field order as declared, lists omitted when empty):

```json
{"launch":{"name":"probe","image_id":"abcdfghijklmnpqrsvwxyz0123456789","vcpu":1,"mem_mib":256,"disk_gib":1,"guest_port":8085,"reach":{}},"boot_epoch":1}
{"launch":{"name":"probe","image_id":"abcdfghijklmnpqrsvwxyz0123456789","vcpu":1,"mem_mib":256,"disk_gib":1,"guest_port":8085,"reach":{}},"boot_epoch":2,"restart":true,"replaces_boot_epoch":1}
{"name":"probe"}
{"name":"probe","boot_epoch":1}
```

### I0.3 Typed refusals

One string code in `vmctlErrorResponse.Code` (`site_instruction.go`'s `Code` field), one HTTP status. A refusal never boots, never writes a record, never raises an epoch, unless the table says it does.

| Code | Status | When |
|---|---|---|
| `wrong_kind` | 403 | an operation not in `siteOpKind`; or an operation whose kind differs from the id's form (a computer operation with `service:*`, a service operation without it) |
| `principal_vm_mismatch` | 403 | `CheckPrincipalVM` fails |
| `invalid_launch` | 400 | a bound, pattern or unknown-field failure |
| `reach_not_supported` | 400 | a non-zero `Reach` (slice 1) |
| `service_not_declared` | 403 | the name is not in the site's ceiling file |
| `service_ceiling_exceeded` | 403 | vcpu, memory, disk or reach above the site's own declaration |
| `service_budget` | 409 | the sum of running and starting services plus this one exceeds the site's static budget, or free disk is below the site's minimum; reserved nothing; retry later |
| `release_missing` | 409 | the site does not hold `ImageID` in its service release directory (the site is behind its deploy): home waits, counts no crash |
| `image_not_a_service` | 409 | the release has no `service.json` |
| `image_name_mismatch` | 409 | `service.json` names another service |
| `launch_digest_mismatch` | 409 | a start at epochs already obeyed with a different `Launch.Digest()` |
| `stale_epoch` | 409 | placement epoch behind what the site has obeyed (existing `errStaleInstruct`) |
| `below_stop_floor` | 409 | placement epoch at or below the stop floor (existing floor rule, `host_ops.go:283-296`) |
| `boot_epoch_held` | 409 | the site holds another boot epoch (existing, `site_mode.go:555-560`) |
| `not_proven_down` | 409 | the process table cannot say (existing `errNotProvenDown`) |
| `disk_shrink` | 409 | `DiskGiB` below an existing image's size (slice 1: also refused above it; no resize in slice 1) |
| `image_not_current` | 409 | `Launch.ImageID` is not the image the site's own ceiling file names for this service (a stale-but-named or a not-yet-deployed image): **home waits, counts no crash, restarts nothing** (I0.7.10) |
| `already_running` | 409 | a start with `Restart:false` or a different boot epoch while the record proves the service runs (I0.14) |
| `restart_required` | 409 | a record exists at this placement epoch and the start did not say `Restart` (I0.14) |
| `nothing_to_restart` | 409 | `Restart:true` or `service_restart` with no record at this placement epoch, or `ReplacesBootEpoch` not equal to the record's boot |
| `starting` | 409 | the record is an unproven `starting` boot and the request is neither `service_restart` nor `service_status` (never success) |
| `site_change_refused` | n/a (home-side) | the catalog moves a placed service to another site, or re-adds a tombstone at another site (I0.9) |
| `jailer_required` | 409 | the jailer is off, unprepared, or the VM slice is missing (the manager's `decideConfinement` would launch direct) |

### I0.4 The route and kind table (`service_types.go`, consulted by `SiteController.handle`)

`handle(op, ...)` looks `op` up first. Missing is `wrong_kind` (default deny). Then `KindOfID(in.ComputerID)` must equal the table's kind. `siteOpKind` contains **exactly the registered operations**, nothing for the future: the 16 computer rows and the 4 service rows. Operations a later station will add (`service_quiesce`, `service_checksum`, `service_image_*`, `service_supersede`, `service_restore`, S8) are **absent**, so they are default-denied; a test lists them by name (`deferredServiceOps`) and asserts none is in the table or registered.

| Operation (signed `Op`) | Route | Kind | Slice 1 |
|---|---|---|---|
| `status` | GET `/internal/site/status` | computer | R (today) |
| `preflight` | POST `/internal/site/preflight` | computer | R |
| `quiesce` | POST `/internal/site/quiesce` | computer | R |
| `checksum` | POST `/internal/site/checksum` | computer | R |
| `image_read`, `image_read_live`, `image_digests`, `image_write_blocks`, `image_received`, `image_write`, `image_finish` | `/internal/site/image/*` | computer | R |
| `start`, `stop`, `stop_for_restart`, `supersede`, `restore` | `/internal/site/{start,stop,stop-for-restart,supersede,restore}` | computer | R |
| `service_start` | POST `/internal/site/service/start` | service | R (S2b) |
| `service_status` | GET `/internal/site/service/status` | service | R (S2a: refuses, answers a typed status; S2b: real) |
| `service_stop` | POST `/internal/site/service/stop` | service | R (S2b) |
| `service_restart` | POST `/internal/site/service/restart` | service | R (S2b) |

The forward (`siteforward.Prefix`) is not an instruction and is untouched. Test (S2a): a fake mux collects every pattern `RegisterSiteRoutes` adds; the set of operations they wrap equals the table's keys exactly; for each of the 16+4 routes, a request with a mismatched (op kind, id form) pair, and one with a mismatched (id, VM id) pair, is refused with the codes above and changes no state.

### I0.5 Status, for both kinds (`host_types.go`)

```go
// EndpointStatus gains these, all omitempty. (BootEpoch, StartedAtMove,
// StoppedAt already exist: host_types.go:57-58,78.)
//   Kind         string `json:"kind,omitempty"`          // "computer" | "service"; both kinds report it
//   ObeyedEpoch  int64  `json:"obeyed_epoch,omitempty"`  // highest placement epoch this host has obeyed for the id (HostController.st.Epochs); both kinds
//   RunningImage string `json:"running_image,omitempty"` // SERVICES ONLY: the release id the running VM was launched from; "" when not running, unknown or starting
//   LaunchDigest string `json:"launch_digest,omitempty"` // SERVICES ONLY: Launch.Digest() of the boot in the record; "" for none
// A service never reports RunningRelease, LaunchRelease or GuestRelease (the
// computer ring's notions: site_mode.go:251-267). A computer never reports
// RunningImage. Which one a consumer reads is decided by Kind.

// ServiceStatus is the body of GET /internal/site/service/status?name=<name>:
// an EndpointStatus plus the budget view, JSON-encoded as one object (the
// embedded fields are flattened by encoding/json).
type ServiceStatus struct {
	EndpointStatus
	Budget       ServiceBudgetView `json:"budget"`
	CeilingImage string            `json:"ceiling_image,omitempty"` // the release id the SITE's ceiling names for this service ("" if undeclared): home reads it to decide wait vs start
}
// Units: MemMiB is MemMiB+ServiceVMMOverheadMiB summed over starting and
// running service records; DiskGiB is the VIRTUAL size (the sum of DiskGiB, not
// bytes allocated). TotalMiB/TotalGiB come from the site's ceiling file.
type ServiceBudgetView struct {
	MemMiBUsed  int `json:"mem_mib_used"`
	MemMiBTotal int `json:"mem_mib_total"`
	DiskGiBUsed  int `json:"disk_gib_used"`
	DiskGiBTotal int `json:"disk_gib_total"`
}
```

`service_status` is read-only: it never binds a VM id and never writes. For an id with no binding it answers 200 with `Running:false`, `Unknown` from the process table, and `Kind:"service"`. It needs no ceiling file (a site that cannot start a service can still say what it sees).

### I0.6 The site's own ceiling file (`service_ceiling.go`, rendered by the SITE's nix, `VMCTL_SERVICE_CEILING`, default `/etc/choir/service-ceiling.json`)

The site declares what it will ever run **and which image of each service it considers current**; home's instruction selects within it. Rendered on the site's own system from the same `choirSite.services.<name>` option set that home's catalog is rendered from (the site builds its images from its own commit, so `image` is the id of the image its own configuration names). A compromised or confused home cannot exceed it, and cannot make the site run an older image of the name.

```go
type ServiceCeilingFile struct {
	Schema   int                       `json:"schema"`   // 1
	Budget   ServiceBudget             `json:"budget"`
	Services map[string]ServiceCeiling `json:"services"` // key: service name
}
type ServiceBudget struct {
	MemMiB         int `json:"mem_mib"`           // ceiling on the sum of MemMiB+ServiceVMMOverheadMiB over starting and running services
	DiskGiB        int `json:"disk_gib"`          // ceiling on the sum of virtual DiskGiB
	MinFreeDiskGiB int `json:"min_free_disk_gib"` // free space on the state filesystem that must remain after a start
	MinFreeMemMiB  int `json:"min_free_mem_mib"`  // MemAvailable that must remain after this start and every other starting service's charge (I0.7.8)
}
type ServiceCeiling struct {
	Image      string `json:"image"`        // the release id the SITE's own configuration names for this service (releaseIDRE)
	MaxVCPU    int    `json:"max_vcpu"`
	MaxMemMiB  int    `json:"max_mem_mib"`
	MaxDiskGiB int    `json:"max_disk_gib"`
}
```

Example (a test fixture): `{"schema":1,"budget":{"mem_mib":1024,"disk_gib":16,"min_free_disk_gib":32,"min_free_mem_mib":4096},"services":{"probe":{"image":"abcdfghijklmnpqrsvwxyz0123456789","max_vcpu":1,"max_mem_mib":256,"max_disk_gib":1}}}`. The ceiling's reach is **not in the slice-1 type** (a service's reach is zero; the S7 change adds `reach` additively when a class exists to declare). A missing or unreadable file means **no service may start** (`service_not_declared`), exactly as a site with no instruction key starts nothing (`cmd/vmctl/site_mode.go:77-91`). Strict decode (`DisallowUnknownFields`).

The checks in `StartService`, in this order, all under `HostController.mu` except the disk reads (the lock covers the record writes and the sums): the (op, id, VM id) fence; `Launch.Validate()`; the name is declared; `Launch.ImageID == ceiling.Image` else `image_not_current`; the release is held, loads, has `service.json` naming `Launch.Name` (`release_missing`, `image_not_a_service`, `image_name_mismatch`); sizes within the ceiling; the state machine (I0.14); the budget (I0.7.8). Trust assumption stated, not hidden: "the site holds the image" means a directory under the service release directory that `serviceReleaseByID` loads (regular files, valid `release.json`, `service.json`); it does **not** hash the store disk. The directory is written by the site's own root activation from the site's own build, which is the trust boundary; hashing 1 to 3 GiB at every start is not proposed.

### I0.7 Semantics frozen

1. **Planned restart vs stop floor (one rule).** `service_restart` is a planned stop of the one boot named (`boot_epoch`, as `StopForRestart` does, `host_ops.go:680-740`) that leaves **no stop floor and no marker**; the start half is `service_start{Restart:true, ReplacesBootEpoch}` at the **same placement epoch** with a **higher boot epoch**. `service_stop` is the stop floor: it leaves a floor at the placement epoch; a start at or below it is `below_stop_floor`. In slice 1 nothing but a commit and a deploy can end a floor (there is no operator route and no `OperatorStart`); S7a adds both. **Recovery of an unproven `starting` record uses `service_restart`, not `service_stop`** (I0.14): it is valid for a `starting`, `running` or floor-free `stopped` record, stops whatever process the record names or finds none, leaves no floor, and is then followed by `service_start{Restart:true}`. A `starting` record is never answered with success.
2. **A catalog reload never bumps a placement epoch.** `EnsureService` creates a row at epoch 1, returns an existing placed row unchanged **if its site equals the catalog's**, and revives a tombstone at its next epoch **only at the tombstone's own site**; any other site is `site_change_refused` (I0.9).
3. **Catalog removal is stop, never delete.** An entry that disappears gets `service_stop` (a floor) and its row is tombstoned (`RemoveService`); the state directory, `data.img` and release stay. **The supervisor never starts, restarts or stops-for-restart a `removed` row**: it iterates `ListServices(ctx, false)` (placed rows) for all supervision. The only message it may send to a removed row is the one `service_stop`: at the moment `RemoveService` reports `changed`, and once more at each vmctl start for each tombstone whose site still reports the service running (so a failed removal stop is retried, and a running service cannot outlive its tombstone).
4. **The catalog is the only authority for `desired`.** `desired:"stopped"` makes the supervisor issue `service_stop`; `desired:"running"` never overrides a floor the site holds (`StoppedAt >= placement epoch` is "down by instruction, left alone", as `site_watch.go:~190` does for computers). The database holds no `desired`.
5. **Crash and hold, durable at home.** The supervisor restarts a service seen down on two looks in a row, at most 3 times in an hour (`RecordServiceRestart`, I0.9: one transaction, `SELECT ... FOR UPDATE`, entries older than the window pruned, the 4th request is refused and returns `held=true` **without appending**). The hold is derived from the stored restart times: it lifts by itself when fewer than 3 remain inside the window (the computer watcher's rule, `site_watch.go:30-35`), survives a vmctl restart and a catalog reload, and `held_at` and `held_reason` are written by `RecordServiceRestart` for the alarm only (cleared by the next successful append). A `SERVICE-HELD` line is logged each tick the held service is seen down.
6. **Every boot is cold; nothing resumes.** Planned restart and crash restart are the same to the guest.
7. **Kind is persisted, and the empty kind is a computer.** `siteVMRecord` gains `Kind` (`json:"kind,omitempty"`); the launch record gains `Kind` and `Service`. A record written before this change has no kind and **means computer**; no migration. A record whose kind is empty but whose VM id begins `service-` (or whose directory does) is **inconsistent and fails closed**: no operation is accepted for it and a line is logged. An operation whose table kind differs from the stored kind is `wrong_kind`.
8. **Static budget, a MemAvailable floor, release on every failure.** Under `h.mu`, `StartService` computes: Σ charge over service records in phase `starting` or `running` (charge = `MemMiB + ServiceVMMOverheadMiB`) plus this charge must be within `budget.mem_mib`, the virtual disk sum within `budget.disk_gib`; free disk after the start at least `min_free_disk_gib`; and `MemAvailable` (one read of `/proc/meminfo`, `hostAvailableMemMiB`, `site_mode.go:591`) at least `min_free_mem_mib` + this charge + the charge of every other service in phase `starting` (their memory is not yet resident). The record in phase `starting` **is** the reservation: it is written under the lock before the boot, and every path that does not end in a running VM (release, jailer, secrets-free image prep, boot, OOM-score failure, record save failure) removes or restores the record or sets it `stopped`, which releases it; a `stopped` or absent record counts nothing. A service VM's `oom_score_adj` is 900, set by the manager after boot; a failure to set it stops the VM and releases. Test: concurrent starts that together exceed the budget, exactly one passes; each failure path releases; a computer booting beside a service does not change either answer except through `MemAvailable`.
9. **Role fence in slice 1 (the smaller of the two options).** A controller whose role is home **refuses to start** (the process exits with a typed message, before it serves or reconciles anything) if any `service-*` directory exists under its VM state directory, any `service-*` Firecracker process is live, or its site state file holds a record of kind service; and `StartService` on a home-role controller is `wrong_kind`. `RefuseHomeWithServices(stateDir, liveVMs, siteStatePath) error` is called in `cmd/vmctl/main.go` right after `ResolveRoleChecked` (`main.go:44`). The cost is stated: flipping a site that runs a service to home needs the service stopped and its directory moved away first (an operator act on a planned flip); the computers' guests keep running while vmctl is down (guests outlive vmctl). S5b removes the refusal, after adding the reaper skip, the start order and the backup guard. This replaces the process-text precondition of revision 2.
10. **Image skew between home and a site.** Home names the image its own commit's catalog names; the site's ceiling names the image **its own** commit builds, and reports it as `ServiceStatus.CeilingImage`. They differ during a deploy (home first, then Node A follows) and whenever a site fails to follow. The supervisor compares `CeilingImage` with the catalog's image **before** it sends a start: if they differ it sends nothing, leaves a running service as it is, counts no restart, writes no record, and logs once per change of the pair `SERVICE-IMAGE-WAIT site=<..> site_image=<..> home_image=<..>`; it proceeds on the tick where they match. A `service_start` that reaches the site with another image anyway is `image_not_current` (a typed refusal the supervisor treats the same way: wait). A service that crashes during the skew stays down, visibly, until the two agree, rather than running an image the site does not name.

### I0.8 The launch record and manager seam (`internal/vmmanager`)

```go
// ServiceConfig is VMConfig.Service. A nil Service is the computer path, byte
// for byte. EVERY field is required: there are no defaults on this path
// (applyLaunchDefaults, manager.go:1318, is not called for a service), and the
// manager resolves paths itself from ImageID: a caller never supplies one.
type ServiceConfig struct {
	Name           string       // serviceNameRE; VMConfig.VMID must equal "service-"+Name
	ImageID        string       // releaseIDPattern; resolved under the service release directory
	VCPU, MemMiB   int
	DiskGiB        int          // creates a blank sparse ext4 data.img at this size when absent; never seeds a checkout; never shrinks
	GuestPort      int
	Reach          ServiceReach // vmmanager's own copy; zero in slice 1
	LaunchDigest   string
	PlacementEpoch int64
	BootEpoch      int64        // the reserved boot epoch; ServiceLaunchRecord.BootEpoch is this
}

// The guest contract: the guest must answer GET /health with 200 on GuestPort
// (the manager's only probe, manager.go:3066-3092); what makes it answer is
// the image's business (the health responder of nix/service-guest.nix, which
// answers 200 only while the workload unit is active). Nothing about the
// workload unit is passed on the kernel command line. The kernel command line
// of a service is: the release's kernel-params, console=ttyS0,115200 reboot=k
// panic=1 and the i8042 arguments, guest_port=<n>, vm_id=<id>, epoch=<boot>,
// and ip=<guest>::<host>:255.255.255.252::eth0:off. No choir.* argument.

// launchRecord (guest_launch_record.go) gains:
//   Kind    string                `json:"kind,omitempty"`    // "" is a computer; "service" a service
//   Service *ServiceLaunchRecord  `json:"service,omitempty"`
type ServiceLaunchRecord struct {
	Name           string       `json:"name"`
	ImageID        string       `json:"image_id"`
	LaunchDigest   string       `json:"launch_digest"`
	VCPU           int          `json:"vcpu"`
	MemMiB         int          `json:"mem_mib"`
	DiskGiB        int          `json:"disk_gib"`
	GuestPort      int          `json:"guest_port"`
	Reach          ServiceReach `json:"reach"`
	PlacementEpoch int64        `json:"placement_epoch"`
	BootEpoch      int64        `json:"boot_epoch"`
}
// vmmanager.ServiceReach is a field-for-field copy of vmctl.ServiceReach (the
// packages do not import each other); cmd/vmctl's adapter (toManagerServiceConfig,
// beside toManagerVMConfig, main.go:475) maps them and a test fails if the
// structs' JSON field sets differ.
```

Rules, each a test in S3a or S3b: a VM whose state directory name begins `service-` or whose record says service is a service **whichever says it** (the most restrictive wins); a service VM with a missing, unreadable or inconsistent record gets **no tap rule beyond the anti-spoof drop and no egress ACCEPT at any rebuild point, and is never adopted with computer rules**; `VMConfig.Service != nil` with any of: a token, an envelope, `NewComputer`, `ComputerKind`, an owner id, a kernel path, a store-disk path, kernel params, is `invalid_launch`.

### I0.9 SQL (`internal/placement`, one idempotent schema step; named in the catalog read of `EnsureSchema`, `store.go:332-336`, the 2026-12-05 `site_guests` lesson)

```sql
ALTER TABLE placements ADD COLUMN IF NOT EXISTS kind TEXT NOT NULL DEFAULT 'computer';

-- The kind is the id's form, in the database. Existing rows are all computers
-- and satisfy it. left() and not LIKE, so no escape rules apply. The CHECK says
-- NOTHING about a service's state, stuck mark or target site: the S8 mover will
-- define its own states (revision 3: leaving them out keeps the CHECK from
-- foreclosing it). Slice-1 code writes only 'placed' and 'removed' for a service.
ALTER TABLE placements ADD CONSTRAINT placements_kind_form CHECK (
  kind IN ('computer', 'service')
  AND ((kind = 'service') = (left(computer_id, 8) = 'service:'))
  AND (kind <> 'service' OR computer_id ~ '^service:[a-z][a-z0-9-]{1,30}$')
);

CREATE TABLE IF NOT EXISTS service_state (
  name        VARCHAR(31) NOT NULL PRIMARY KEY CHECK (name ~ '^[a-z][a-z0-9-]{1,30}$'),
  restarts    TEXT        NOT NULL DEFAULT '[]',  -- JSON array of RFC3339 UTC times of supervisor restarts, newest last
  held_at     TIMESTAMPTZ NULL,                   -- alarm only; set when a restart was refused, cleared by the next append
  held_reason TEXT        NOT NULL DEFAULT '',
  updated_at  TIMESTAMPTZ NOT NULL
);
```

(Revision 3 drops `desired` and `operator_stopped_epoch` from `service_state`: the catalog is the one authority for `desired`, and operator stops arrive with S7a.) The constraint is added once, guarded by a catalog read of `pg_constraint` (tolerating SQLSTATE `42710`, as `ddl` tolerates `42701`, `store.go:~360`), inside the same advisory-locked step. `placementColumns` (`store.go:858`) gains `kind`; `Placement` gains `Kind string `json:"kind"``. The statement `UPDATE placements SET stuck = 'abandoning@unknown' WHERE state = 'recovering' AND stuck = ''` (`store.go:376`) gains `AND kind = 'computer'`.

```go
var ErrWrongKind = errors.New("placement: wrong kind of principal for this call")
var ErrSiteChangeRefused = errors.New("placement: a service is not moved by the catalog: remove it, and an operator deletes its disk, first")

func (s *Store) List(ctx context.Context) ([]Placement, error) // kind='computer' only (changed: today every row)
// ListServices: placed rows only unless includeRemoved. The supervisor passes false.
func (s *Store) ListServices(ctx context.Context, includeRemoved bool) ([]Placement, error)
// EnsureService, one transaction, SELECT ... FOR UPDATE on the row:
//   no row                  -> insert at epoch 1, state 'placed' (created=true)
//   placed, same site       -> return unchanged (created=false); NEVER bumps
//   placed, other site      -> ErrSiteChangeRefused
//   removed, same site      -> revive at epoch+1, state 'placed' (created=true)
//   removed, other site     -> ErrSiteChangeRefused (the disk stays where the tombstone says)
func (s *Store) EnsureService(ctx context.Context, name, siteID string) (p Placement, created bool, err error)
// RemoveService tombstones a placed row (state 'removed', epoch kept) and
// reports whether it changed a row; removing a removed or absent row is (false, nil).
func (s *Store) RemoveService(ctx context.Context, name string, observedEpoch int64) (changed bool, err error) // conditional (S5a1 review): `UPDATE ... WHERE kind = 'service' AND state = 'placed' AND epoch = ?`
// Every existing computer mutator (Ensure, EnsureAll, Move, CompleteMove,
// SetStuck, BeginMove, Reclaim, Rollback, Remove, BeginHold, ResumeHold,
// FinishAbandon, LockComputer) begins with guardComputer(id) and returns
// ErrWrongKind for a service form. Get(id) reads both kinds.

type ServiceState struct {
	Name       string
	Restarts   []time.Time
	HeldAt     *time.Time
	HeldReason string
	UpdatedAt  time.Time
}
func (s *Store) ServiceState(ctx context.Context, name string) (ServiceState, error) // a missing row is the zero state
// RecordServiceRestart: ONE transaction (INSERT ... ON CONFLICT then SELECT ... FOR UPDATE).
// It prunes times older than at-window, and if at least max remain it sets
// held_at/held_reason/updated_at and returns held=true WITHOUT appending;
// otherwise it appends at, clears held_at/held_reason, sets updated_at, returns false.
func (s *Store) RecordServiceRestart(ctx context.Context, name string, at time.Time, window time.Duration, max int) (held bool, err error)
```

Whether `service_state` survives a tombstone and a re-add at the same site: **yes** (keyed by name, untouched by `RemoveService`/`EnsureService`); there is no purge in slice 1, and a site change is refused, so a name never changes site while a row or a disk exists. Both are tests.

### I0.10 Every reader and writer of `placements`, one test each (S1)

| # | Reader or writer | Where | Required behavior | Test |
|---|---|---|---|---|
| R1 | `Store.List` | `store.go:883`; `SiteWatcher.Tick` (`site_watch.go:127`), `HandlePlacements` (`placement_gate.go:536`, the proxy's snapshot, `client.go:713-729`) | computers only | seed a service row; assert absent from `List`, from the `/internal/vmctl/placements` JSON, and that `Tick` makes no `m.Computer` call for it |
| R2 | `Store.StuckRows` | `store.go:1099`; its consumers in `cold_move*.go` | computers only (`WHERE kind = 'computer'`) | service row never listed |
| R3 | `Store.StuckRowsNeedingOperator` | `store.go:1416`; `Mover.ReportStuck` (`cold_move.go:949`) | computers only | same |
| R4 | `Store.Get` | `store.go:867`; `Mover.enter` (`cold_move.go:487`); corpusd and gateway fences (`platform/placement_fence.go:68`, `gateway/placement_fence.go`); `platform/tape_purge.go:475` | reads both kinds; `Mover.enter` returns `ErrWrongKind` for a service form before the lock; the fences read by id and a service never presents one | every public `Mover` method with a service id returns `ErrWrongKind` and takes no lock |
| R5 | `ResolveRelayed` and `BindSiteGuest` | `placement/relayed.go:104,128` | `BindSiteGuest` refuses a service form; `ResolveRelayed` finds none | test both |
| R6 | site retirement and adopt-home preconditions | `enroll.go:223`, `store.go:660-661` | **count every kind on purpose**: a site with a service placed cannot be retired and adopt-home refuses naming it | seed; assert the refusal text names the service |
| R7 | startup rewrite of `recovering` rows | `store.go:376` | gains `AND kind = 'computer'` (the CHECK no longer forbids a future service state, so the statement is scoped) | a service row in `recovering` inserted by hand is untouched |
| R8 | writers `Ensure`, `EnsureAll`, backfill | `store.go:908,1242`; `placement_gate.go:473-512` | `guardComputer`; backfill writes only registry computers | `Ensure("service:x")` and `EnsureAll` with a service form return `ErrWrongKind`; the CHECK rejects a row built by hand with the wrong pair |
| R9 | writers `Move`, `CompleteMove`, `SetStuck`, `BeginMove`, `Reclaim`, `Rollback`, `Remove`, `hold`, `FinishAbandon` | `store.go:959-1307` | `guardComputer` first | table-driven, one call each |
| R10 | tombstone by registry removal | `placement_gate.go:222,435` | computers only | a service form is refused |
| R11 | `siterelay` registry | `siterelay/registry.go:34` reads `sites` only | unchanged | no test needed; stated |
| R13 | the supervisor's list | `ListServices(ctx, false)` | placed rows only; a tombstone is never started or restarted (it may receive the one removal stop, I0.7.3) | remove `probe` with the supervisor running: no `service_start` is sent for it on any later tick |
| R12 | the proxy | `proxy/placement_route.go` reads R1's snapshot | unchanged | covered by R1 |

### I0.11 The home-side fake and the supervisor's contract (`service_endpoint.go`)

```go
// ServiceEndpoint is one site as the supervisor sees it: a SiteClient over the
// tunnel, or (S5b) home's own host. Every method's placement epoch is the
// instruction's PlacementEpoch; id is "service:<name>". Each method maps to
// exactly one route and body of I0.2 and I0.4; answers are the typed refusals
// of I0.3 as *ServiceRefusal (errors.As), never a string match.
type ServiceEndpoint interface {
	SiteID() string
	Status(ctx context.Context, id string, placementEpoch int64) (ServiceStatus, error)   // GET service/status?name=
	Start(ctx context.Context, placementEpoch int64, spec ServiceStartSpec) error         // POST service/start
	Stop(ctx context.Context, id string, placementEpoch int64) error                      // POST service/stop {name}; leaves a floor
	Restart(ctx context.Context, id string, placementEpoch, bootEpoch int64) error        // POST service/restart {name, boot_epoch}; leaves no floor
}
type ServiceRefusal struct { Code string; Status int; Detail string } // implements error

// HostController methods behind the four routes (host_ops.go), each a new
// function; none edits a computer method:
//   func (h *HostController) StartService(spec ServiceStartSpec, in SiteInstruction, boot func(ServiceLaunch, int64) (*VMInstanceInfo, error)) error
//   func (h *HostController) StatusService(name string, in SiteInstruction) (ServiceStatus, error)
//   func (h *HostController) StopService(name string, in SiteInstruction) error
//   func (h *HostController) RestartService(name string, bootEpoch int64, in SiteInstruction) error

// FakeServiceEndpoint (service_endpoint_fake.go) implements it over an
// in-memory site that obeys the state machine of I0.14 (floors, epochs, boot
// epochs, digests, ceiling, budget, typed refusals), so S5a1 and S5a2 do not
// need a real site, and S2b asserts the fake and the real controller give the
// same answer to every row of one shared case table (service_endpoint_cases_test.go,
// generated from the state-machine table).
```

### I0.12 The catalog (`service_catalog.go`, written by home's nix, `VMCTL_SERVICE_CATALOG`)

```json
{ "schema": 1,
  "services": [
    { "name": "probe", "image": "<32-char release id>", "site": "node-a",
      "vcpu": 1, "mem_mib": 256, "disk_gib": 1, "guest_port": 8085,
      "persistence": "cache", "reach": {}, "desired": "running" } ] }
```

Strict decode (`DisallowUnknownFields`: `secrets`, `needs`, `host_ports` are unknown in slice 1 and a row carrying them is refused). A row that fails `Validate`, names `persistence: "kept"` (refused: no mover, `kept_not_supported`), repeats a name, or names a site that is not an active site in `sites` is **skipped and reported, never fatal**; the other rows load; an unreadable file or a bad top level loads nothing and vmctl still serves (computers are unaffected). A missing file is an empty catalog (data, not a switch). Read once at start; no hot reload (a services change restarts home's vmctl anyway, C18). Image, vcpu, memory, disk and guest port are checked against the placed site's ceiling **by the site**, not by home.

### I0.13 What I0's tests prove, on their own

`CheckPrincipalVM` over a table of pairs; `Validate` over every bound and pattern; `Digest` stable across field-order and reach-sort permutations; a canonical-JSON round trip with `DisallowUnknownFields` for every type; mutating `ImageID`, `Name`, `Reach` or `Kind`-bearing id of a signed start body invalidates the body hash (`site_instruction.go:84-87`, reuse the existing signer in the test); the route table has no row for an unregistered operation; the ceiling file and catalog decode, and each refusal case above has a test that names its code. Also: every JSON fixture in I0.2, I0.5, I0.6, I0.12 decodes strictly and re-encodes byte for byte; `Digest` is equal for nil and empty reach lists and for permuted lists; every I0.3 code has a row in the state-machine table or a named check that produces it.

### I0.14 The state machine of the four service routes (phase x operation)

The site's record for a service has a **phase** (`none`, `starting`, `running`, `stopped`), the boot epoch it holds, the placement epoch it was started under, the launch digest, and the controller's **floor** (`StoppedAt`, the highest placement epoch at or below which nothing starts). **Liveness** is read for every request by `liveState` and `trackedUp` (`host_ops.go:479,472`; `untracked` is `up` with no tracked VM): `up` (a tracked running VM), `untracked` (a process the manager does not track), `down`, `unknown` (the process table cannot be read: every mutating operation is `not_proven_down`). `E` is the instruction's placement epoch, `O` the highest epoch obeyed, `F` the floor. Order of checks: fence (op, id, VM id), then `E < O` is `stale_epoch`, then the rows below; `E > O` raises `O` only when an operation is accepted. A refusal changes nothing.

`service_start` (spec: boot epoch `b`, `Restart` flag `r`, `ReplacesBootEpoch` `p`, digest `d`):

| phase | liveness | F vs E | request | answer and effect |
|---|---|---|---|---|
| any | any | `F >= E` | any | `below_stop_floor` |
| none | down | `F < E` | `r=false` | validate, ceiling, budget, then record `starting` (boot `b`), boot; on success `running`; on any failure the record is removed (reservation released): first boot |
| none | up/untracked | `F < E` | any | `not_proven_down` (a process the record does not know) |
| none | down | `F < E` | `r=true` | `nothing_to_restart` |
| starting | untracked or unknown | any | any | `starting` (never success) |
| starting | down | `F < E` | `r=false` | `restart_required` |
| starting | down | `F < E` | `r=true`, `p == rec.boot`, `b > rec.boot` | boot at `b`; record `starting` -> `running` |
| running | up | `F < E` | `r=false`, same `b`, same `d` | **success, no effect** (the one idempotent repeat; it requires the record AND the tracked process AND the same boot epoch AND the same digest) |
| running | up | `F < E` | same `b`, other `d` | `launch_digest_mismatch` |
| running | up | `F < E` | other `b` or `r=true` | `already_running` |
| running | down | `F < E` | `r=false` | `restart_required` |
| running | down | `F < E` | `r=true`, `p == rec.boot`, `b > rec.boot` | boot at `b` |
| stopped (no floor) | down | `F < E` | `r=false` | `restart_required` |
| stopped (no floor) | down | `F < E` | `r=true`, `p == rec.boot`, `b > rec.boot` | boot at `b` |
| any | any | `F < E`, `E > rec.epoch` | `r=false`, process proven down | a new placement epoch: boot at `b > rec.boot` (an operator bump; slice 1 has no writer of one except a new row) |
| any | any | any | `r=true` with `p` not the record's boot | `nothing_to_restart` |
| any | any | any | digest, image, ceiling, budget or release check fails | the typed refusal; **record untouched**; epoch not raised |

`service_stop`:

| phase | liveness | F vs E | answer and effect |
|---|---|---|---|
| any | up/untracked | any | stop, prove down, record `stopped`, floor raised to `E`: success |
| any | down | `F >= E` | **success, no effect** (already stopped at this epoch: idempotent) |
| any | down | `F < E` | record `stopped`, floor raised to `E`: success |
| none | down | any | floor raised to `E`, no record created beyond the floor: success |
| any | unknown | any | `not_proven_down` |

`service_restart` (body `boot_epoch = b`):

| phase | liveness | F vs E | answer and effect |
|---|---|---|---|
| any | any | `F >= E` | `below_stop_floor` |
| none | any | any | `nothing_to_restart` |
| starting, running | up/untracked with process epoch `== b` or an unproven record with `rec.boot == b` | `F < E` | stop (no marker), prove down, record `stopped`, **no floor**: success |
| starting, running, stopped | down | `F < E` | **success, no effect** (already down: the recovery path of an unproven `starting` record) |
| running | up with process epoch `!= b` | any | `stale_epoch` (stops nothing) |
| any | unknown | any | `not_proven_down` |

`service_status` is read-only and answers in every row (I0.5). **The exact F8 sequence** (S2b test): a controller dies mid-start (record `starting`, no process) -> `service_status` shows `Running:false`, phase unproven -> supervisor sends `service_restart(b = rec.boot)` -> success, no floor -> `service_start{Restart:true, ReplacesBootEpoch: rec.boot, BootEpoch: rec.boot+1}` -> `running`. The crash-before-boot sequence: first `service_start` writes `starting`, the boot fails and the controller dies before it restores the record -> the same `service_start` repeat (same `b`, same `d`, `r=false`) is `restart_required` or `starting`, **never success**.

## Stations

Hours are builder-hours of focused work including tests, not review, CI or deploy waits. Class by the CLAUDE.md table. "Sec" is on the guest-security surface list (`nix/guest-security-surfaces.txt:102,118-120`, C22) and carries the `Security-Effect` trailers. Every non-docs landing is expedited (`Ring-Expedite:`).

**Slice 1 is: probe VM on Node A, started by home's instruction, surviving a site controller restart, restarted onto a new image by a deploy that refreshes no computer, held after repeated crashes, with default-nothing reach re-asserted after each restart.** It has no secrets, no reach classes, no operator routes, no mover, no `kept`, no hot reload, and no service on a home host.

### Slice 1

**As built (station S1, 2026-12-06):** `internal/placement/service_store.go` (the service half of the store) and the schema step `ensureKind` in `store.go` (column, then the CHECK under the schema advisory lock, then `service_state` in the schema text and in the catalog read); `guardComputer` and `placement.GuardComputer`; `ErrWrongKind` and `ErrSiteChangeRefused` are `*servicecontract.Refusal` values, so `errors.Is` and `CodeOf` agree. Differences from the table in I0.10, all stricter: R1 to R3 as written; R4 `Mover.enter` also guards before `begin`; R5 `BindSiteGuest` guards and `ResolveRelayed` returns not found for any row whose kind is not computer; R6's "site retirement" is `EnrollSite`'s re-enrolment (nothing else checks placements), both it and adopt-home name the ids; R7 uses `PlacementsRecoveringScopeSQL` (the marked-recovering constraint, which is not scoped by kind, would refuse to validate if a service row ever sat unmarked in `recovering`: slice 1 writes no such row); readers the table missed: the gate's `Admit`, the operator's `GET .../computers/{id}/move`, and the writer `ReleaseSiteGuests`; the guard is the contract's `CheckComputerID` on the trimmed id (stricter than the CHECK, which ties the lowercase prefix only), and the schema step runs `PlacementsKindPrecheckSQL` first and refuses on a legacy row it would make unaddressable. The CHECK does not forbid a service row in `moving` or with a stuck mark (I0.9 is explicit); the S1 failure list's wording that it does is the older text, and the store never writes either. **Named requirement on S8** (S1 review): the `placements_recovering_marked` constraint is not scoped by kind, so any `recovering` service row S8 writes must carry a stuck mark, or S8 must scope that constraint to computers; an unmarked one would fail the schema step's VALIDATE at every start. Entry: `docs/changes/2026-12-06-placements-carry-a-kind.md`.

| ID | What | Class | Landings | Depends | Hours |
|---|---|---|---|---|---|
| **I0** | The frozen contract above: types, validation, the route table, the SQL text, the fake endpoint, test tables. No behavior. | green + yellow | 1 | none | 6 |
| **U1F** | U1-first: boot a plain NixOS guest under the real jailer on Node A with no tap, no vmctl, no computer touched (section "U1-first"). A script in `scripts/proofs/` (developer-side, docs-like: no CI or deploy) plus one lead-run. | yellow | 1 (script) | none; uses appendix A | 6 (about 2 of them the lead's) |
| **S0** | Digest and classifier exclusions: `nix/services/`, `nix/service-guest.nix`, `nix/service-images.nix`, `nix/choir-site.nix`, `nix/choir-site-seam.nix`, `nix/choir-site-pins.nix`, `nix/site-tunnel-rules.sh` (every new `nix/` file the plan creates); a closure check by `nix why-depends --derivation` from the guest toplevel that none is read by a guest closure; classifier cases and tests of the digest and the flags only. F17. | yellow | 1 | none | 5 |
| **S1** | Placements: the `kind` column and CHECK, `service_state`, the store API and `guardComputer`, the twelve readers and writers of I0.10, one test each. | red | 1 | I0 | 10 |
| **S2a** | **The fence, no new boot.** `siteOpKind` table (exactly the registered operations) and its default deny in `handle`; `CheckPrincipalVM` in `bind`; `Kind` and `LaunchDigest` in `siteVMRecord` (empty kind means computer; an empty-kind `service-*` record fails closed); the ceiling-file loader; the new status fields; the four service routes registered as **refusals** (typed `wrong_kind` or a read-only status), `FakeServiceEndpoint`; **the home-role start guard** `RefuseHomeWithServices` and the `wrong_kind` on a home-role `StartService`. Proves the fence with nothing that boots. | red, Sec | 1 | I0 | 18 |
| **S2b** | `HostController.StartService`/`StatusService`/`StopService`/`RestartService` implementing the state machine of I0.14 exactly, the four routes made real, the budget and the MemAvailable floor under `h.mu` with release on every failure, ceiling and image checks, launch digest, image-name check, release-held check, typed refusals, first boot with no image. Against a fake `SiteHost` (the `site_mode_test.go` pattern); a case table generated from I0.14 shared with the fake. | red, Sec | 1 | S2a | 22 |
| **S3a** | vmmanager launch path: `VMConfig.Service`; every refusal of F4; own kernel arguments; blank sized ext4 data image (no checkout seed), never shrunk; the service release directory and `serviceReleaseByID` (a `releaseByID` over a directory parameter, `guest_release.go:128`); jailer required; OOM score 900 after boot; launch record `Kind` and `Service`; reattach from the record. Manager fake-runner tests. | red, Sec | 1 | I0 | 24 |
| **S3b** | Tap policy, **default-nothing only**: the per-tap chain ending in DROP (ESTABLISHED return only), no forward ACCEPT, no INPUT accepts, no DNAT except host-to-guest health, anti-spoof kept; every rebuild point enumerated and fail-closed; IPv6 test; launch record decides; computer constructor output byte-for-byte unchanged (golden). | red, Sec | 1 | S3a (record type); the rule compiler can start on I0 | 18 |
| **S4** | Nix: `nix/service-guest.nix` (microvm base, the network-from-cmdline unit **copied**, health responder that answers 200 only while the workload unit is active), `nix/service-images.nix` (images from the pinned inputs, **no flake edit**, pinned `runCommand`, `service.json`), `nix/services/probe.nix` (including an on-demand reach probe), the materialize script's directory parameter, the activation snippet and `service-releases` in `nix/choir-site.nix`, retention for that directory (**the ids the site's own ceiling file names, the id of each running service's launch record, and the previous ceiling id per service**), the `choirSite.services` options that render both the site ceiling file (with `image`) and home's catalog. | red | 1 | S0, U1F result | 26 |
| **S5a1** | Home, data side: the catalog reader and its validation (I0.12), the placer (`EnsureService` per I0.9: same-site only, no epoch bump on reload, tombstone on removal), `SiteClient` service methods (four calls over the existing `do`), `service_state` use. Against the fake store and `FakeServiceEndpoint`. | red, Sec | 1 | I0 (S1 to integrate) | 14 |
| **S5a2** | Home, supervisor: two looks then restart; recovery of an unproven `starting` record by `service_restart` then `service_start{Restart}`; image change likewise; waits on `CeilingImage != catalog image` and on `image_not_current`/`release_missing` (`SERVICE-IMAGE-WAIT`, no crash counted); `desired: stopped`; removal stops once and never deletes; never touches a `removed` row; 3 restarts an hour then **held** (durable, derived from stored times); `SERVICE-HELD` alarm; the `ServiceStatus` line in vmctl health. Refuses to supervise a service placed on the home site until S5b. | red, Sec | 1 | S5a1, S2b (S1) | 20 |
| **S6** | `scripts/proofs/service-vm.sh` and the staging proof (section "Deployed proof"). | yellow | 1 | all above, deployed | 12 |

**As built (station S2a, 2026-12-06):** the fence and nothing that boots. `SiteController.handle` calls `servicecontract.CheckOpKind` right after `Verify` (so the nonce is spent and the signature, site and window hold) and before the epoch rule and every handler; `siteOpKind` is the contract's `SiteRoutes`, not a second table, and `TestFenceRouteTableIsTheRegisteredSet` walks it against the patterns `RegisterSiteRoutes` registers. The four service routes answer `wrong_kind` "service VMs are not implemented in this build" (the contract, at revision 6, has no code of its own for it: a requested contract change for S2b). `HostController.bind` calls `CheckPrincipalVM`, then `recordKind` (`service_fence.go`). Not in this station, left to S2b: the ceiling-file loader, `StartService` and its `wrong_kind` on a home role, `LaunchDigest` in the record, `RunningImage` and `LaunchDigest` in the status. The home-role guard is `cmd/vmctl/home_services_guard.go`. Paths that reach a VM directory, record or process without `bind` (the claim "every route goes through `bind`" held for the instructed routes only) and are fenced in this station: `BeginOrdinaryStart` (the registry's start), `GuestFor` (the browser forward), `Reconcile` (re-adoption) and `HoldAll` (the image holds at boot).

Landings: **8 red** (S1, S2a, S2b, S3a, S3b, S4, S5a1, S5a2), **4 yellow or green** (I0, U1F, S0, S6) = 12. Builder-hours: 6+6+5+10+18+22+24+18+26+14+20+12 = **181**.

### After slice 1 (not estimated beyond the hours shown; each its own red landing set)

| ID | What | Depends | Hours |
|---|---|---|---|
| **S5b** | Services on a home host: removes the home-role start guard after the following; a service controller on home over the manager (its own state file), started **before** `ReconcileVMProcesses` can run, the reaper skip set (`host_capacity.go:92-170`), the backup guard (`off-host-backup.sh:283`), the static budget there. **Hard blocker before Node A becomes home with a service on it.** | S2b, S3a | 16 |
| **S7a** | Operator route family on home (`/internal/vmctl/services`: list, start, stop, hold clear; `isInternalCaller`), `OperatorStart`; proof of operator stop across a deploy. | S5a2 | 10 |
| **S7** | The worker: reach classes (`dns`, `public_tcp`, `public_udp`, `host_ports` after U5), the `platform_api` macro, secrets (site-owned names), the model files on the disk, the loopback forwarder on a home host, `nix/services/podcast-worker.nix`. | S6, S5b, S7a, U5, U6, U12 | 28 |
| **S8** | `ServiceMover` and the service image routes. | S5a2 | 28 |
| **S10** | Dynamic admission and the pressure order on a home that holds computers and services. | S5b | 20 |
| **S9** | The builder tenant. | S7 | not estimated |

### Failure cases per station (written first, land with the code that passes them)

Old F-numbers are from the 2026-11-28 design; N-numbers are new for two hosts.

- **I0:** every bound and pattern; `CheckPrincipalVM` over a table; digest stability; strict decode of every type; every typed refusal has a test that names its code; the table has no row for an unregistered operation.
- **U1F:** pass criteria in "U1-first".
- **S0:** F17: a change only under `nix/services/`, to `nix/service-guest.nix`, `nix/service-images.nix` or to `nix/choir-site*.nix` leaves the guest digest equal and the classifier's refresh flags unset; a change to `flake.nix` or to `nix/autoputer-vm.nix` still moves it; the closure check finds no guest closure reading an excluded file. No assertion about any host evaluation.
- **S1:** the twelve rows of I0.10; the CHECK rejects a hand-built row with the wrong kind and id form, a service row in `moving` or with a `stuck` mark, a service id with an invalid name; every existing placement test passes untouched; the schema step is idempotent on a database that already has the table and on a fresh one.
- **S2a:** (1) every registered pattern is in `siteOpKind` and the reverse; (2) a computer operation with a `service:*` id and a service operation with a computer id are `wrong_kind` on all 20 routes and change no state; (3) a mismatched (id, VM id) pair is `principal_vm_mismatch` on every route that carries a VM id, including `status` and the image routes; (4) a service operation cannot start a computer's VM id and the reverse, **in both orders of first use** (`bind` first-binder-wins); (5) mutating any byte of a signed service body, the op, the id or the site invalidates the signature; a replayed nonce and a re-target to another site are refused; (6) an operation not in the table is `wrong_kind`; (7) the verifier's `NotBefore` window applies to service routes; (8) no route reads a `ComputerID` or VM id before `handle` has accepted the (op, id) pair; (9) `siteVMRecord.Kind` is written and an operation whose table kind differs from the record's is `wrong_kind` even with a passing id form; (10) a missing or unreadable ceiling file means no service starts and computers are unaffected; (11) the fake and the real controller give equal answers on the shared case table; (12) a computer instruction pairing id A with VM id B is accepted only because home signed it (documents C30), and a service id with any VM id but its derived one is refused; (13) the home-role guard refuses to start with a `service-*` directory, a live `service-*` process, or a service record in the site state file, and starts with none; a role flip with a running service is exercised; (14) an empty-kind record whose VM id begins `service-` fails closed.
- **S2b:** N1 a site starts a service home did not place (wrong site, an id that does not match the launch name, an epoch behind or at a floor, a replay, inside the 30 s after the site's start); N2 the image is not held (`release_missing`, nothing booted, no record, no epoch raised); `image_not_a_service`, `image_name_mismatch`; `launch_digest_mismatch` on a repeat start with a different launch; **every row of I0.14** (the idempotent repeat is success only with record, tracked process, boot epoch and digest equal; the crash-before-boot repeat is never success; the exact F8 recovery by `service_restart`; stop and restart idempotence); `image_not_current` for a stale-but-named image and for a not-yet-deployed one, starting nothing; the MemAvailable floor refuses; every failure path (image, jailer, boot, OOM score, record save) releases the reservation; ceiling and budget: two concurrent starts that together exceed the budget, exactly one passes; `service_budget` reserves nothing; free-disk minimum; F18 any change of `DiskGiB` against an existing image refuses; `Reach` non-zero is `reach_not_supported`; a planned restart leaves no floor and a start at the same placement epoch with a higher boot epoch passes; an operator stop leaves a floor and a start at or below it is `below_stop_floor`; a controller on the home role refuses (`wrong_kind`); N9 the record survives a controller restart (re-adoption reads the kind from it); `StopService` of a computer's id is `wrong_kind`.
- **S3a:** F4 (no token, no credential disk, no `choir.*_url`, no computer artifact, no owner id; each blank is an error, not a default; `resolveGatewayToken` is not called); F5/F-jailer (`jailer_required` when the jailer is off, unprepared, or the slice is missing; a service never joins a computer class to pass `VMCTL_JAILER_ONLY`); F7 (reattach config equals the record's); F15; a data image of an existing service is never recreated, seeded or resized; the OOM score is applied and a failure to apply stops the VM; a service's state directory name never begins `vm-`/`candidate-` (retention, `retention_prune.go:479`); a record with a mismatched `Name`/directory is refused.
  **As built (station S3a, 2026-12-06):** `internal/vmmanager/service_launch.go` (the path), `service_launch_test.go` (the tests, written first). The kind is decided at three places only: `bootVM` (config carries `Service`, or the VM id begins `service-`), `ReattachVMWithConfig` (`vmIsService`: name or record kind) and `tapPolicyFor` (every firewall path). A service is launched by `bootServiceVM`/`launchServiceFirecracker`, written out for the service and not derived from the computer's builders, so the computer path is untouched. Points the plan left open and what was done: (1) `image_not_current` is the site's code (the ceiling names the current image); the manager has no notion of a current service image and refuses only `release_missing`, `image_not_a_service` and `image_name_mismatch`. (2) An existing image's size must EQUAL the launch's; any change is `disk_shrink` (contract revision 6). Image creation is its own idempotent step, `Manager.CreateServiceDataImage(cfg)`, atomic (temporary name, rename) and failing as the pre-effect `image_create_failed`; `BootVM` runs the same step as a no-op before it consumes the boot epoch, and failures after it are `boot_failed`. `Manager.ServiceProvenDown(name)` is the proof of down for S2b's crash recovery: the process table by `--id` for Firecracker AND jailer (the jailer prepends `--id` to Firecracker's argv), the launch witness `process.json` (pid and start time), the pid file, and the tracked instance, with any doubt an error; `BootVM` uses the same witness (`not_proven_down`). S2b's obligations from this: every recovery or restart calls `CreateServiceDataImage` before `BootVM` (BootVM never creates, so a missing image is `boot_failed`, which looks like any post-image failure); a `boot_failed` for a missing image is never retried as a boot alone, and a client reads `service_status` first. The record's placement epoch is the launch's; a later `EffRecordEpoch` raises the site's record, not this file, and reattach does not read it. (3) The command line has no `persistent=` argument (the contract lists none). (4) No balloon device and no data discard in slice 1. (5) Reattach also requires a jailer confinement receipt, and refuses (adopting nothing, killing nothing) without a valid record or with one. (6) `hostNet.seedSkip` (in S3a only; S3b replaces it with the tap-name rule, see its note): vmctl's start seeds an egress ACCEPT for every live tap by address; in this station it skips every service tap whose state directory exists, and a tap whose directory is gone is seeded as before. (7) The tap policy is `applyServiceTapPolicy`, which installs nothing; **S3b replaces its body** and adds the INPUT side: until then S3a adds no INPUT rule for the tap (neither the anti-spoof drop nor an explicit drop), so what the host's own INPUT policy does with a guest packet to the tap's host address is not shown by anything here, and a service must not be started on a host until S3b has landed (merge order already puts S3b before S4, the first image).
  **As built (station S2b, 2026-12-06):** `internal/vmctl/service_host.go` (the four methods, the seam, `reconcileServices`), `service_routes.go` (the handlers), tests `service_host_test.go` and `service_host_harness_test.go` (written first; the harness drives the real `SiteController` over signed HTTP against a fake `SiteHost` that implements the new optional `ServiceHost` seam: `CheckServiceRelease`, `ServiceJailerReady`, `CreateServiceDataImage`, `ServiceProvenDown`, implemented by `cmd/vmctl`'s `siteHost` over the manager and by two new read-only manager checks). Every case of `ServiceEndpointCases()` passes against the real controller, and a seeded random walk compares the fake and the real controller. Differences from the plan's text: `StartService(spec, in)` takes no `boot` function (the seam is the host's `BootVM`); the home role is `HostConfig.Role != "site"` (the empty value is home, so a controller built anywhere but `NewSiteController` refuses); an untyped error of the seam is typed by the code of its step (`release_missing`, `jailer_required`, `image_create_failed`), never a 500; the manager's own boot-epoch reservation is consumed by `BootVM` (the controller does not call `ReserveBootEpoch` for a service), so a manager refusal such as a stale reservation is `boot_failed` with the record stopped; liveness is the manager's `ServiceProvenDown` (not `LiveVMs`); the budget's pending reservation (`svcPending`) covers the gap between admission and the record; status never binds. Service calls skip the old stale check in `handle` (it answered an untyped 409) and judge the epoch in `serviceAdmit`, after body validation, with the code `stale_epoch`. An epoch below 1 is refused by the instruction verifier (401) before any handler, so `invalid_launch` for it is reachable by direct call only. **The obeyed epoch (review 1, B2), the reading taken:** the record rules (`statemachine.go`) already settle it: every accepted effect raises the obeyed epoch, and `EffNone` is reachable only at the record's own placement epoch, where the obeyed epoch already is E (every record write sets both). A running repeat at a NEWER epoch is not success: it is `already_running` (row `NewerEpoch`), which raises nothing, so there is no code-less success that leaves the obeyed epoch behind. The code still raises and persists the epoch on an `EffNone` success if it were ever behind (the conservative reading; unreachable by the invariant), in all three ops; the shared case "a running repeat at a newer epoch is already_running and raises nothing" pins the reachable half. **The epoch is judged twice (review 2, B4):** at admission and again under `h.mu` once the per-service lock is held (`serviceRecordForWrite`), and `notBehindLocked` guards every record write, so an instruction that waited out a higher-epoch one answers `stale_epoch` and writes nothing. A failed image step binds nothing (the bind follows the image). Reconcile checks a record's digest, ignores null records (logged) and acts on no record in a home-role controller. **Residual (review 3):** a caller that cannot take the per-service lock answers `starting` at once without re-judging the epoch; its retry, once the lock is free, is judged and is `stale_epoch` if it is behind. **Null records:** a null record in the state file is skipped in every scan and ledger (logged once per id) and is refused `wrong_kind` where it is the targeted id (`serviceRecordLocked`, and `bind` for computers), never read as absence and never overwritten; the sites audited are listed in the change entry. The binding of a VM id is written in the same save as the instruction it belongs to, so a refusal persists nothing. **`stopped` needs a down proof (B1):** the manager's error from `BootVM` is not taken to mean nothing runs; `settleFailedBoot` proves down first and otherwise leaves the record `starting` and answers `starting`. **No typed code exists for a failed state save** (I0.3 names none): a save that fails before a boot is a 500 with the text "the host's state cannot be saved" and changes nothing; after a boot it is the boot's own failure. Free disk is read on the service's own state directory when it exists, else the state directory. `StatusService` reports budget totals of 0 when no ceiling is declared (the fake does the same). Not done here: the home-side `ServiceEndpoint` over `SiteClient` (S5a1), `NewSiteController`'s production wiring beyond the ceiling loader (the service release directory is the manager's), a real-host proof. Entry: `docs/changes/2026-12-06-a-site-starts-stops-and-restarts-a-service.md`.
- **S3b:** F6: after boot, after reattach, after a firewall rebuild (`ensureTap`), after `reconcileAtStart`, after `ensureGuestEgressPolicy`, after a computer's boot on the same host, a service tap reaches **nothing** (no host service port, no DNS, no public address, no other VM, no IPv6) and a spoofed source from it is dropped; N6 reattach installs the record's policy; N7 `reconcileAtStart` does not seed a service tap's egress ACCEPT, by directory name or record, and a service with no record gets none; the `CHOIR-SVC-*` chain and jump are removed on stop and on a failed start; the computer constructor's output is byte for byte unchanged; the IPv6 drop covers the service tap (C28).
  **As built (station S3b, 2026-12-06):** `internal/vmmanager/service_tap.go`, tests `service_tap_test.go`, host proof `scripts/proofs/service-tap-netns.sh`. Deviations from the plan's text, each deliberate: (1) flat per-tap rules in filter INPUT and FORWARD, and in the MANGLE table's FORWARD chain (which runs first, so the forward closure does not depend on the order of the filter jumps; chosen over a single `CHOIR-SVC-FWD` chain re-asserted by `ensureBaseLocked`, which would have changed every computer's FORWARD ruleset), not a `CHOIR-SVC-<tap>` chain in mangle (a RETURN inside a builtin chain would skip the host's own INPUT rules, a chain needs `-X` that the manager never runs, and the ownership comment already removes flat rules on stop, failure and orphan sweep; no chain, so no chain-name limit to meet); (2) the policy reads the launch record's guest port: the only thing let through INPUT is the guest's TCP reply from that port on an ESTABLISHED flow; (3) an invalid record gives the closed variant, not nothing; (4) the kind of an interface is its NAME: a service's tap is `vm-0` + 11 base32 characters (`tapNameForVMID` of a `service-` id), a computer's is `vm-` + 12 characters from an alphabet without `0`, so the sets are disjoint; vmctl's start closes every live service-named interface totally, or gives it its policy from a readable valid launch record, and treats every other interface exactly as before (no list or pattern of computer ids, no state-directory, record or process classification). `Manager.Start` now returns an error (a live service tap that cannot be filtered): `cmd/vmctl` exits on it, and S2b's site controller, which owns the manager's start on a site, must propagate it the same way and not discard it. IPv6 is the existing global `-i vm-+` drop (tested for names of length 2 and 31). The global mangle egress chain was not touched: it only RETURNs or DROPs, so its jump's position relative to anything cannot add an ACCEPT. What S4's probe image must provide for the guest-side proof: the health responder, the `ip=` network unit, and an on-demand reach probe (a request to the health port asks the guest to attempt, now: TCP to the tap host address on 22, 80, 443, 8082 to 8089, UDP 53 to it, TCP to a public address, to another guest's address and to the host's loopback, a connection from source port 8085, ICMP, and IPv6 link-local to the host) and report which succeeded; it needs `CAP_NET_RAW` only for ICMP.
- **S4:** F12 (a service image id a running service, a launch record or the site's ceiling names is never pruned, nor the previous ceiling id; `guest-releases` retention output is unchanged with a service directory present); the service image's `nix eval` drv path is equal across a docs-only change and across an unrelated commit; `nix eval` of `go-choir-autoputer-vm` and of `.#guest-image` is **unchanged** and `flake.nix` is not edited (the host `go-choir-b` evaluation is **expected to change**, by the new options, directory and activation only: reviewed, not asserted equal); the health responder answers 200 only while the workload unit is active; determinism: the image is built from the pinned nixpkgs, and two evaluations with different host nixpkgs give one id.
  **As built (station S4, 2026-12-06):** `nix/service-guest.nix` (the microvm base, the network unit copied from `nix/autoputer-vm.nix`, the health responder: socat on the `guest_port=` of the command line, one `nix/services/health-handler.sh` per connection, `GET /health` is 200 only while `choirService.workloadUnit` is `systemctl is-active`), `nix/service-images.nix` (a function over `flake.lock` with `builtins.fetchTree` of the locked nixpkgs, nixpkgs-kernel and microvm; one image per `nix/services/<name>.nix`; the final `runCommand` is the pinned nixpkgs's; the image holds `vmlinux`, `initrd`, `storedisk.erofs`, `rootfs.ext4`, `kernel-params`, `build.json`, `guest-image-manifest`, a fixed `release.json` (floor digest the string `service-image`, epochs 0, no commit) and `service.json` `{"schema":1,"name":...}`; its release id is the first 32 characters of its store path name, known at evaluation), `nix/services/probe.nix` (a `sleep infinity` workload and `GET /reach?tcp=HOST:PORT&gw=PORT&dns=NAME`, `nix/services/probe-reach.sh`: the caller names every target, the repository holds no address), and in `nix/choir-site.nix` the options `choirSite.services.<name>` (`site`, `vcpu`, `memMiB`, `diskGiB`, `guestPort`, optional maxima that default to the declared sizes) and `choirSite.serviceBudget`. One declaration renders home's catalog (`/etc/choir/service-catalog.json`, on home only) and each site's ceiling file (`/etc/choir/service-ceiling.json`, on a site only, with `image`; a site that declares nothing still renders an empty one), a site's activation snippet `go-choir-service-release` (the existing materialize script, which already took the directory as its second argument, now also copies `service.json`), the `service-releases` tmpfiles rule and vmctl's read-only path for it (both hosts), and on a site the unit and 30-minute timer `go-choir-service-release-retention` running `scripts/node-b-service-release-retention`. Nothing is declared in this station: `choirSite.services` is empty, so no image is built or materialized by the deploy of S4; S6 declares the probe. Retention keeps the ceiling's ids, the `service.image_id` of every `vm-state/service-*/guest-release.json`, the previous id per service (the newest other image whose `service.json` names it, by `first_current_at`), anything under 2 hours old and any image whose `service.json` cannot be read, and deletes nothing, exiting non-zero, when the ceiling file is missing or its shape is wrong (every service an object with a release-id image under a service-name key), a launch record that exists does not name a release id, a `service-*` state entry is a symlink or the state directory is unreadable; it deletes nothing and exits 0 while a `.tmp-*` tree is under an hour old. Only a file that does not exist counts as absent. An image whose `service.json` or `installed.json` is unreadable or odd is kept. Tests: `scripts/test-node-b-service-release-retention.sh` (F12, and the guest retention's output identical with a service directory beside it), `scripts/test-service-health-handler.sh`, `scripts/test-service-image-eval.py` (guest drvPaths and `flake.nix` unchanged, image drvPath equal across a docs-only and an unrelated change, one id under two host nixpkgs, the host's changes listed, the rendered files against the Go keys). **Not proved:** that any image builds or boots (nothing was built; the Mac cannot build x86_64-linux), that socat serves the responder in a guest, that the reach probe's `/dev/tcp` connects behave on the guest's bash, and that a hard link from `service-releases` into a jail works with the read-only path (the guest-releases directory has the same arrangement, but it is U11's question for this directory). Plan departures: the previous ceiling id is the newest other image of the service, not a recorded id (the ceiling file holds only the current one); `service_status`'s `RunningImage` is untouched; the catalog's path is `/etc/choir/service-catalog.json` by convention (no vmctl code reads `VMCTL_SERVICE_CATALOG` yet; S5a1 should default to it).
- **S5a1:** F13 (a bad row is skipped and reported, others load; an unreadable file loads nothing and vmctl serves; a missing file is an empty catalog); F14 (removal stops once, never deletes; a reload does not bump an epoch); `EnsureService` for each row of I0.9 (a site change and a re-add at another site are `ErrSiteChangeRefused`; a same-site re-add revives at the next epoch (S5a2: and clears its crash count, a re-add being an explicit start)); `kept` refused; a name in two rows; a site that is not active; secrets, `needs`, `host_ports` fields are refused as unknown.
  **As built (station S5a1, 2026-12-06):** `internal/vmctl/service_catalog.go` (`ReadServiceCatalog`, `ReadServiceCatalogWithSites`, `ServiceHome`), `service_placer.go` (`ServicePlacer.Apply`), `service_site_client.go` (`SiteServiceClient`, `NewServiceSiteEndpoints`), `cmd/vmctl/service_home.go`. Two readings stricter than the plan: (1) only a catalog that decoded is authoritative; an absent file is an empty catalog but removes nothing (the plan's "a missing file is an empty catalog" and "yields no action" are both kept), while `{"schema":1,"services":[]}` is a deliberate empty one and does remove; (2) a skipped bad row protects its name from removal, and a bad row whose name cannot be read protects every service for that pass. The sweep (now the contract's rule, revision 6) reads status at the row's epoch every pass and stops any tombstone that is running or whose floor is below the row's epoch, retrying a refusal next pass. `desired: "stopped"` is refused by the decoder: stopped then running is remove then re-add. The client treats `starting` and an applied `boot_failed` as "read status before sending again" (`NeedsStatusRead`). The placer and the supervisor are not run at start; S5a2 supplies the real store (S1) and the tick.
- **S5a2:** F8 (a record left `starting` by a controller restart: `service_restart` then `service_start{Restart}` at a higher boot epoch, no floor; never `service_stop`); F9 (three restarts in an hour, the fourth held, durable across a vmctl restart, lifts when the window passes); N3 (a service is never in the ring walk, deploy plan, idle sweep, retention, `SiteWatcher`); N10 (a site restart: the supervisor sees the record and does nothing); N12 and I0.7.10 (home names an image the site's ceiling does not: wait, no crash counted, one log line per change of the pair, proceed when they match); N15 (a stopped-by-instruction service is not revived); N9 (home restarts mid-start: no second start at the same epochs); a tombstoned service is never started on any later tick; the refusal to supervise a home-placed service.
  **As built (station S5a2, 2026-12-06):** `internal/vmctl/service_supervisor.go` (`ServiceSupervisor.Tick`, `Run`), `cmd/vmctl/service_home.go` (`startServiceSupervisor`, called from `main.go` on the home role right after the catalog is read; main cancels it at shutdown and waits before the database closes). Each tick runs the one placer first (the catalog is read once, so the tombstone sweep's retry of a failed removal stop is the tick, not the next start) and then supervises; the next tick starts one interval (30 s) after the last ended, so an overrun delays and nothing overlaps. Choices where the plan was silent: unknown (any error, an unreachable or silent site, `Unknown`) resets the run of looks, and a site that failed once is silent for the rest of the pass; a floor at or above the row's epoch is checked before the image wait; healthy needs `StartedAtMove == row.Epoch` (an old copy after a failed removal stop and a re-add is replaced); a service with no record is started at once at boot 1, and a non-wait refusal of that start or of `service_restart` is counted against the same bound; a restart is `service_restart(boot)`, then `RecordServiceRestart`, then `service_start{Restart, Replaces: boot}` at boot+1 (the count is durable before the boot); a start answered `image_not_current`, `release_missing` or `starting` is remembered as a wait (no `service_restart` while status is unchanged; the owed start is probed on a status change or after 5 minutes); the bound is read before anything is sent and the store's `held_at`/`held_reason` are written when it engages; looks and waits are keyed by (name, site, epoch); a placed row the catalog does not name, placed on home's own site, or whose catalog site differs is not supervised, and the placer refuses an entry naming home. Not covered here: N3 (no ring walk, deploy plan, idle sweep, retention or `SiteWatcher` path sees a service) is S1's R1 to R13, unchanged by this station; no computer function was edited; every call has a deadline (status 20 s, start `serviceCallTimeout`, stop and restart 60 s) and the placer's sweep shares the pass's silent-site set; a re-add clears the crash count; the true N9 window needs S2b's real controller; the `ServiceStatus` line in vmctl health is not built. A start refused for another reason after the stop half (for example `disk_shrink`) leaves the service stopped, counted and held.
- **S6:** the proof below.

### U1-first: the cheapest real test that a plain NixOS guest boots under the jailer

**What it answers:** does a plain NixOS guest (no Choir module) built from the pinned inputs boot, with the pinned 6.18.57 kernel, an initrd that mounts an erofs store disk and a data disk, under the real jailer and the real Firecracker of Node A, and run a unit. That is the unknown S3a and S4 would otherwise be built on. **What it cannot answer** until S3a exists: vmctl's launch code (today no route can launch a VM with its own kernel and store disk: the site start route passes no artifact paths, `site_mode.go:561-566`, so a blank field takes the computer's image) and the tap, health probe and `ip=` network, which are S6 step 1. The nearest substitute, below, runs the same jailer with the same arguments by hand.

**How the lead runs it on Node A without touching a computer** (read-only toward everything that exists; nothing under `vm-state`, no tap, no iptables rule, no vmctl, no `vm-*` id):

1. Build the image on the build VM (`ssh choir-agents`), not on a host: the appendix A expression extended with a `runCommand` that copies `vmlinux` (from `kernel.dev`), `initrd`, `storedisk.erofs` and `kernel-params`, and a probe unit that prints `U1-OK` and `/proc/cmdline` to the console. About 100 to 300 MB; copy those four files to a scratch directory on Node A on the same filesystem as the service release directory will be (the check that `reflink` and hard links work there is part of U11).
2. As root on Node A, make `<scratch>/u1` and a 64 MiB blank ext4 `data.img` (`mkfs.ext4`). Build the jail by hand as `jailerArgs` does (`internal/vmmanager/confinement.go:380-432`): `jailer --id u1probe --exec-file <the jailed static Firecracker, VM_JAILER_FIRECRACKER_BIN> --uid 910000 --gid 910000 --chroot-base-dir <scratch>/u1/jail --new-pid-ns --cgroup-version 2 -- --no-api --enable-pci --config-file /config.json`. **uid 910000 is outside vmctl's VMM range 900000 to 904095** (`confinement.go:36-37`), so none of vmctl's VMM-uid rules apply to it. Copy the four files and a `config.json` into `<chroot>/root/`, owned by that uid. The config is `buildFirecrackerConfig`'s shape (`manager.go:2068-2270`) with **no `network-interfaces`**: boot-source `vmlinux`, `initrd`, `boot_args` = `kernel-params` + `console=ttyS0,115200 reboot=k panic=1`; drives `store` (read-only, the erofs) and `data` (read-write); machine 1 vCPU, 256 MiB.
3. Give it **no `--cgroup` and no `--parent-cgroup`** (so it creates nothing under vmctl's VM slice). Assumption, not verified: the jailer then sets up no cgroup; if it insists on one, name a throwaway parent that is not the VM slice.
4. Run it for at most 60 seconds with stdout to a file. **Pass:** the file contains `U1-OK` and the command line, no kernel panic, `scripts/vmm_confinement_verify.py --vm u1probe --expect jailer` (read-only; its jailer checks read `/proc`) shows uid 910000, `CapEff = CapPrm = 0`, `NoNewPrivs 1`, `Seccomp 2`, a pid and mount namespace of its own. **Stop** by `kill` of the one pid in `<chroot>/root/firecracker.pid` (its own pid, never `pkill`), then remove `<scratch>/u1`. Afterwards `ip link`, `iptables -S` and the computers' status are as before (the lead compares).
5. If it fails: nothing was built on it. A failure in the kernel, initrd, erofs or guest userspace is fixed in `nix/service-guest.nix` (S4); a failure in the jailer's own flags or chroot is a launch-code fact for S3a; a failure only in "no cgroup" is U2.

### Deployed proof

S6 `scripts/proofs/service-vm.sh`, run on staging by the lead (ssh to Node A for what no route exposes), reading `service_status` and the six computers' status through home after each step. Every step re-runs the **on-demand reach probe** the probe image serves (a request to the guest's health port asks it to try, now: a host service port on its tap address, DNS, a public address, another guest's address, an IPv6 address; it answers which succeeded), and dumps the service tap's firewall rules for a diff.

0. Record, for each of the six computers, `BootEpoch` and `RunningRelease`, and the release id and `guest-content-digest` of the deployed base. Deploy S4 and S5a. **Expect and record: no computer is refreshed** (the refresh plan is empty; all six boot epochs unchanged; the digest equal). If D1 option A had been taken, expect and record the one-time refresh of every computer as its cost.
1. Declare the probe in the catalog and deploy: home places it on Node A and instructs the start; `service_status` shows healthy, `RunningImage` the declared id, `BootEpoch` 1, `ObeyedEpoch` the placement epoch; the reach probe: **everything denied**.
2. Restart Node A's controller: same Firecracker pid, **same `BootEpoch`** (read from status), same `RunningImage`; reach probe re-run: everything still denied; the rule dump equals step 1's (**N6, N7**).
3. Restart one computer on Node A (the drill account's, by the existing restart in place): the service's `BootEpoch` unchanged; reach probe re-run: still denied; the rule dump unchanged (computer boot's `ensureGuestEgressPolicy` and `ensureTap` did not widen the service tap).
4. Deploy with no image change: `BootEpoch` unchanged.
5. Deploy a change only under `nix/services/probe.nix`: a new `RunningImage` and a **higher `BootEpoch`** for the probe; **no computer's boot epoch moves** (compare to step 0); the refresh plan lists no computer; `guest-content-digest` equal between base and head; reach probe re-run, all denied. **Deploy skew:** home names the new image before Node A follows, so the supervisor must log `SERVICE-IMAGE-WAIT` (site image old, home image new), restart nothing and count no crash; when Node A follows, the restart happens. Record the observed order.
6. Kill the probe's Firecracker process (the one pid, by the lead) **four times within an hour**: assert exactly three restarts (`BootEpoch` rises by three), the fourth left stopped, a `SERVICE-HELD` line in home's log, the `service_state.held_at` row set, a computer unaffected; restart home's vmctl: the hold persists (the supervisor does not restart it).
7. Commit `desired: "stopped"` and deploy: the probe stops with a floor (`StoppedAt >= ObeyedEpoch`); deploy again: it stays stopped. (Operator start, and an operator stop surviving a deploy, are proved with S7a, which adds the route.)

Pass criteria are the values named, read from status, never from a log line alone.

### Lanes, merge order, and the schedule, honestly

**Lanes that start the moment I0 lands** (each in its own lane, `lane new <name> --base origin/main`):

- **Lane N (nix):** S0, then U1F's lead-run, then S4. S0 first and alone: it must precede any other edit under `nix/`.
- **Lane P (placements):** S1.
- **Lane F (fence):** S2a, then S2b. S2a does not need S1 (different packages).
- **Lane M (manager):** S3a, then S3b. S3b's rule compiler is a pure function and can be written beside S3a; it merges after S3a's record type.
- **Lane O (home):** S5a1, against the fake store and `FakeServiceEndpoint`; then S5a2.
- **Lane L (lead):** the S6 script, in parallel; the lead-run of U1F.

Six lanes are open at once. **Merge order** (each a rebase, a review, CI, a staging deploy): I0, S0, S1, S2a, S3a, S2b, S3b, S4, S5a1, S5a2, S6.

**Critical path (builder time):** I0 6 + S2a 18 + S2b 22 + S5a2 20 + S6 12 = **78 hours**; the other lanes fit inside it (nix 5+26 = 31, manager 24+18 = 42, placements 10, home data 14), provided S5a1 and S1 do not wait.

**Why 78 hours is not the schedule.** There are **12 landings, 8 of them red on guest-security surfaces**. Each red landing needs two model-review seats (one of them an interactive CLI run, with a Sonnet fallback on a rate limit) and, on a blocking finding, a re-review; then a rebase, the whole uncached suites of the packages it touches and of every package that imports them (`internal/vmctl`, `internal/vmmanager` and `internal/placement` are large; the shards or the build VM), CI, a staging deploy, the Node A follow, and the verification of the deployed commit. Deploys serialize (one at a time, with the follow). If a landing completes from author to verified deploy in one working day, and 8 red landings take 1.5 rounds of review on average, the merge queue is about **12 to 16 working days** to the end of S6 even with six lanes writing in parallel. This is an estimate from the shape of the process, not a measurement of past landings; the number to watch is **red landings that need a second round**, and each avoided blocker is a day.

**What cannot be parallelised:** the review of the security-surface landings (the same two seats), staging deploys and Node A's follow, S0 before any other `nix/` edit, S6 after everything is deployed, and the lead's U1F run (before S3a and S4 are *relied on*, not before they are started: S3a is vmmanager Go code that does not need the boot to be proved; S4 is wasted work if U1F fails, so S4's nix is not started until U1F passes, and the contingency is in the unknowns).

**If U1F fails:** S3a, S1, S2a, S2b, S5a1 and S5a2 do not depend on it and continue; S4 and S3b are held; the failure is a fix in `nix/service-guest.nix` (a guest fact) or in the launch flags (S3a).

## Unknowns, and how to find out cheaply

| # | Unknown | Cheapest test and where |
|---|---|---|
| U1 | Does a plain NixOS guest boot under the jailer with Node A's kernel and Firecracker? | **Now station U1F** (above). The build is on the build VM; the run is the lead's, by hand, no computer touched. |
| U2 | Is the jailer prepared on Node A (the VM slice present, the `jailer` and the static Firecracker named)? | A service refuses to start without it (`jailer_required`), so the first S6 step reports it; earlier, the controller's startup log line "jailer ready" and `vmm_confinement_verify.py` on a computer (read-only). Not read here: Node A's configuration is outside this repository. |
| U3 | How does Node A's own configuration import this repository's modules, and what must it add? | Under D1 option B it needs only to set the new `choirSite.services` options (the site ceiling and the catalog come from them) and nothing in its specialArgs: the service images are built from the pins in `flake.lock`, read by the module itself. Confirm by reading Node A's configuration (the lead). |
| U4 | Does the erofs store disk of a small guest closure boot with the same `kernel-params` shape? | Appendix A prints `kernelParams`; U1F boots them. |
| U5 | Does home's proxy (8082) accept an operator bearer key from a tap source address, and does its guest-identity layer interfere? | Read `internal/proxy/guest_authority.go` and the operator route's auth; then one call from the probe on a home host. Gates S7, not slice 1. (The DNAT keeps the guest's source address, `guest_reach.go:66-70`, so the proxy does not see loopback.) |
| U6 | The worker's model and VAD files: where from, how big, on the persistent disk? | `cmd/podcast-worker/main.go` `serve` requires `--model` and `--vad-model` (`:148`). Size `disk_gib` from them. The "few GiB" is the owner's estimate. |
| U7 | The cost of a flake edit on Node A's six computers | **Moot under option B.** Only if option A is ever taken: `scripts/guest-content-digest` and the classifier on a scratch branch. |
| U8 | Can a service image be built with no edit to `flake.nix`? | **Answered: yes** (appendix A). Pure evaluation, with `fetchTree` of the locked revisions, on a laptop. Not yet built or booted (U1F, S4). |
| U9 | Does a service VM give memory back (free-page reporting, the balloon)? | `firecrackerBalloonConfig(cfg)` is called for every VM (`manager.go:2263`); whether the guest returns pages is measured on the probe after S6. |
| U10 | Does Node A back up anything, and does a `kept` disk need it? | Node A's configuration. Every service is `cache` until answered (a catalog row with `kept` is refused). |
| U11 | Must the service release directory be on the same filesystem as the jail base, for reflinks and hard links? | The materialize script reflinks (`node-b-guest-release-materialize`), the jailer links the store disk (`jail_shared.go`); check the mount layout on Node A, and test in U1F by placing the scratch directory where `service-releases` will be. |
| U12 | Does the home hairpin really drop (read from the rule, not run)? | One probe from a guest on a home host to the platform's public name: expect a timeout. Gates S7. |
| U13 | How long the 30 s `NotBefore` window after a site controller restart delays the supervisor | Bounded in code (`site_instruction.go:48,120-126`, retries in `site_client.go:100-125`); confirm in S6 step 2. |
| U14 | Does the CHECK constraint add cleanly on the live control database, and how long does it hold the table? | `placements` has about ten rows; the step runs inside the advisory-locked schema transaction (`store.go:741-760`). Rehearse on a copy of the schema in a scratch Postgres in S1's tests. |
| U15 | Does `ReconcileVMProcesses` run before a service controller could finish re-adopting on a home host? | Read `cmd/vmctl/main.go` start order and the sweeper start (`ownership.go:1317-1347`) for S5b; a test that starts both in the production order. Slice 1 has no service on a home host. |

## Decisions for the owner or the lead

- **D1** How service images are built. Default **option B**: inside the host module from the inputs `flake.lock` pins, no edit to `flake.nix` (U8 answered). Option A (a flake output) costs one refresh of every computer and a cold boot at the next wake of each hibernated one, because `flake.nix` is on the guest floor.
- **D2** Service images have their own release directory (`/var/lib/go-choir/service-releases`), not `guest-releases` (retention there keeps the newest other release as `previous`, so a service image would displace a computer's rollback target). Default: yes.
- **D3** Reach is explicit data per entry and a ceiling in the site's own nix; classes and the `platform_api` macro return with S7 after U5 and U12. Slice 1: default-nothing.
- **D4** Node A's own configuration sets the `choirSite.services` options (small, outside this repository, by the lead). Under option B it passes nothing new.
- **D5** Persistence: every service is `cache` until U10 is answered.
- **D6** Node A stays a site until S6 passes; a flip to home with a service on it is refused by the controller itself (I0.7.9) until S5b lands, so the owner's "Node A becomes home" either waits for S5b or begins with the services stopped and their directories moved away.

## Appendix A: U8, the evaluation that answers it (run 2026-12-06, a laptop, no host)

The service image's inputs are read from `flake.lock` and fetched by `narHash`, so the evaluation is pure and needs no flake that names them. This is the expression S4 adopts, reduced to what the test needs (a plain NixOS guest, `microvm.nixosModules.microvm`, the pinned kernel line, the attributes `mkGuestImage` copies, `flake.nix:816-847`):

```nix
let
  lock = builtins.fromJSON (builtins.readFile ./locked.json);   # a copy of flake.lock
  pin = n: let l = lock.nodes.${n}.locked; in builtins.fetchTree {
    type = "github"; owner = l.owner; repo = l.repo; rev = l.rev; narHash = l.narHash; };
  nixpkgs = pin "nixpkgs"; kern = pin "nixpkgs-kernel"; microvm = pin "microvm";
  system = "x86_64-linux";
  sys = import (nixpkgs + "/nixos/lib/eval-config.nix") {
    inherit system;
    modules = [
      (microvm + "/nixos-modules/microvm")
      ({ lib, ... }: {
        boot.kernelPackages = (import kern { inherit system; }).linuxPackages_6_18;
        networking.hostName = "probe";
        system.stateVersion = "26.11";
        systemd.services.u1-ok = { wantedBy = [ "multi-user.target" ];
          serviceConfig = { Type = "oneshot"; RemainAfterExit = true; StandardOutput = "journal+console"; };
          script = "echo U1-OK; cat /proc/cmdline"; };
        microvm = { hypervisor = "firecracker"; interfaces = []; shares = [];
          storeOnDisk = true; storeDiskType = "erofs";
          volumes = [{ image = "data.img"; mountPoint = "/mnt/persistent"; size = 1024; }]; };
      })
    ];
  };
in { toplevel = sys.config.system.build.toplevel.drvPath; storeDisk = sys.config.microvm.storeDisk.drvPath;
     bootDisk = sys.config.microvm.bootDisk.drvPath; initrd = sys.config.system.build.initialRamdisk.drvPath;
     kdev = sys.config.boot.kernelPackages.kernel.dev.drvPath;
     kernel = sys.config.boot.kernelPackages.kernel.version; kp = builtins.concatStringsSep " " sys.config.microvm.kernelParams; }
```

Run as `nix eval --json 'path:<dir>#x'` with `flake.nix` = `{ outputs = _: { x = import ./eval.nix; }; }` (pure evaluation: a flake's own files only). Result: it evaluated; kernel **6.18.57** (the pin and the security floor); `toplevel`, `storeDisk` (erofs), `bootDisk`, `initrd` (file name `initrd`, as `mkGuestImage` uses) and `kernel.dev` derivations exist; `kernelParams` begin `8250.nr_uarts=1 root=fstab loglevel=4 lsm=landlock,yama,bpf init=<store path>/init regInfo=<...>/registration`, the shape `vmmanager` appends its runtime arguments to (`manager.go:2160-2188`). **Not shown:** that it builds (no build was run) or boots (U1F). A caveat that decides the design: the final assembly of the image directory must use the pinned nixpkgs (`import nixpkgs { inherit system; }`), not the host's `pkgs`, or Node A and Node B would compute different release ids for one commit.

**As built (station S6 script, 2026-12-07):** `scripts/proofs/service-vm.sh` with `--observe`, `--full [--steps]` and `--selftest` (fixtures in `scripts/fixtures/service-vm-proof/`, wired into `scripts/gates`). Steps 0, 1, 2 and 6 run unattended; 3, 4, 5 and 7 check an act the lead does. Isolated as unknown, to settle on the first real run: the service status (derived, not the signed `service_status`), the guest's health URL, the exact supervisor log text, the `service_state` read (`PROOF_HOME_SQL`), and the tap name (taken from the S3b proof). Run only against fakes so far.
