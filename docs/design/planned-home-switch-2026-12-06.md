# The planned switch of home: a cold procedure on shipped snapshots

Standing: undecided | kind: wanted | settled-by: two review seats, then the
rehearsals of section 5 and the switch itself on staging | note: one agent's
reading of origin/main cd3122887 (scratch export), the lane trees `home-role`
(commit 31b0b16ee, which landed on main while this was read) and
`state-ship` (d280530cf plus uncommitted edits), on 2026-12-06. Nothing was
run on a host. Node A's private configuration was not read.

Nothing here is built unless a line says so and names the file.

## 0. The frame, and what it replaces

The owner ruled on 2026-12-06 that up to 20 minutes of downtime is acceptable
for a major feature upgrade, and pre-approved a window of about fifteen
minutes with home down on Node B for the state move
(`docs/definitions/choir-multi-host-2026-12-06.md:247-250`). Two earlier
rounds of the switch were sent back (`docs/design/multi-host-2026-12-02.md:1050-1100`).
Their seven findings, and what answers each here:

| Finding (design doc lines 1059-1086) | Answer in this design |
| --- | --- |
| 1. The return cannot run: `adopt-home` refuses while the old home holds computers | The forward switch is legal today (Node B holds no computer). The return needs station T2 (section 6): the guard becomes "no live realization and nothing moving", with every computer held across the switch (section 3, step W1) |
| 2. Stopping services by name is not a fence; timers, sockets, a reboot bring a writer back | The home role is carried by the writable state subvolume itself plus a claim file inside it; every home unit requires a gate that checks the claim; the old home's subvolume is made read-only and a "left" marker is written before the new home's copy is made writable (section 2) |
| 3. Promotion is the point of no return; stop first, read the final position from the stopped cluster, check before promoting | There is no streaming and no `pg_promote()`. The final snapshot is taken after a clean stop, carries a quiesce claim, and is verified (claim epoch, `pg_controldata` "shut down") before it is made writable; the point of no return is the first PostgreSQL start on the new home (step W8) |
| 4. Forwarding the public address over the tunnel breaks what services trust | The forward is TCP pass-through (layer 4) with a PROXY v2 header: TLS ends on the new home's edge, which keeps its refusals and its loopback hop; nothing on the old home sees plaintext or is trusted (section 3, W10) |
| 5. More state lives outside the database than copied | All of it is in the one subvolume except keys; keys are copied once and compared every pass by the shipping manifest; the files the services rewrite while running are copied again inside the window (section 3, W4) |
| 6. A non-deleting pull leaves repacked segments | Snapshots, not file copies: a received snapshot is exactly one instant |
| 7. An uncapped slot fills home's disk | No slot, no streaming (`docs/design/multi-host-2026-12-02.md:1111-1116`) |

And the problem record
(`docs/problems/a-host-in-its-site-form-is-flipped-back-by-the-next-deploy-2026-12-06.md:25-45`):
a host put in its other form by hand is switched back by the next deploy,
which builds and switches the default form. This design has no second form:
both hosts carry both roles' units in one system, and a role is a fact on
the host that the deploy does not touch (section 2).

The reframe the brief proposes holds: with 20 minutes allowed, the switch is
a cold procedure on the snapshot shipping already being built. The standby is
the replica plus a host whose system can take the home role.

## 1. Preconditions

Each is a check the switch program (station B6) runs, refusing on a miss.
"Built" names the file; everything else is a build item of section 6.

| # | Precondition | How it is checked | Status |
| --- | --- | --- | --- |
| P1 | Home's state is one btrfs subvolume (`@state`, mounted at one path, called `<STATE>` here) on both hosts' root filesystems, at the same path | `btrfs subvolume show <STATE>` on the home; on the site, the replica root and `<STATE>`'s parent are the same filesystem (`stat -f`) | not built: the one-time move on Node B (design doc 1181-1194) is station B2 |
| P2 | Every file in `<STATE>` is owned by a numeric owner equal on both hosts | `find <STATE> \! -uid 0 \! -uid 71` and the same for groups is empty on the home; `id -u postgres` is 71 on both | see below; holds by construction if P1's layout is as specified |
| P3 | The same PostgreSQL package (major 17, pgvector) and the same glibc on both hosts | the store path of `config.services.postgresql.finalPackage` is equal on both evaluated systems | requires Node A's private flake to follow this repository's nixpkgs (section 4.4) |
| P4 | Shipping is current | the replica's newest complete snapshot is under 20 minutes old, no pass in progress, the last 24 hours of incremental passes have a 95th-percentile duration under 2 minutes | built in lane `state-ship` (status file, `nix/choir-state-ship.nix:345-359`), never run on a host |
| P5 | A rehearsal passed on a snapshot under 6 hours old | `status.json` `rehearsal.checks` (`docs/reference/STATE-SHIP.md:65-90`) | built in lane `state-ship` |
| P6 | The key manifest is equal | the replica's last pass compared it (`internal/stateship/manifest.go` `BuildManifest`) | built; needs the exclusions of B1 |
| P7 | Both hosts run the same go-choir commit | each host's deploy receipt and `nixos-version --json` revision | Node A follows by `ci.yml:1679-1731` |
| P8 | No move, recovery or stuck placement | `SELECT ... FROM placements WHERE state IN ('moving','recovering') OR stuck <> ''` is empty (the same query `AdoptHome` refuses on, `internal/placement/store.go:656-670`) | built |
| P9 | Node B holds no placement | `placements` rows with `site_id = 'node-b'` and state not `removed` are none | true since 2026-12-06 06:39 UTC (mission file line 122) |
| P10 | Node A can carry home's services beside its six computers | Node A's `MemAvailable` minus the peak resident memory of home's units on Node B over 24 hours (systemd `MemoryPeak` per unit) is at least `choirHome.pressure.minMemoryAvailableMiB` (4096 on Node B, `nix/node-b.nix:755-758` in the lane) plus 2 GiB | not measured. On 2026-12-06 Node A had 18 of 31 GiB free with five computers (design doc 1035-1036); the paper has moved there since |
| P11 | Disk: Node A free space at least 100 GiB after the state is received; Node B can receive incremental passes | `df` | the replica's free-space rule refuses every pass below a full send's room (below); fix in B1 |
| P12 | The certificate for the public name has at least 30 days left and is copied into Node A's web server storage | `openssl s_client` against Node A's edge in the dress rehearsal | hand work |
| P13 | The reverse incremental send was proved on the two real hosts | rehearsal R0 (section 5) | not run |
| P14 | Outside 02:25-03:05 UTC (backup, follow quiet window, `ci.yml:1725-1726`), 04:30 UTC (rehearsal timer, `nix/choir-state-ship.nix:232`) and 12:00-13:00 UTC (the digest slots, `nix/choir-home.nix:1873-1885`) | clock | |
| P15 | Land freeze: no push to main | the lead holds the land queue; the switch marker makes both deploy gates refuse (B4) | |

**Owners of files in the state subvolume.** From the units that write the
trees the specification puts in `state` (design doc 1118-1126):

- root (0): auth (`StateDirectory = "go-choir/auth"`, `nix/choir-home.nix:926`),
  maild (`:1063`), corpusd's file store (`:1134`), front importance (`:1315`),
  the controller's registry and receipts (vmctl runs as root,
  `nix/choir-site.nix:344-353` lists its capabilities), the gateway's files.
  Every go-choir unit runs as root with no capability
  (`nix/choir-site.nix:97-101`).
- postgres (71, group 71): the data directory. 71 is NixOS's static id
  (`nixos/modules/misc/ids.nix`, `postgres = 71` for both uid and gid, read
  from a local nixpkgs source; the locked revision was not checked, but the
  static table does not change between releases), assigned by the
  PostgreSQL module (`nixos/modules/services/databases/postgresql.nix`,
  `uid = config.ids.uids.postgres`).
- Not in `state`: the DynamicUser units (goproxy and pkgmirror,
  `nix/choir-home.nix:2527,2576`; the embedder, `nix/embedder.nix:139`), whose
  numbers differ per host by design, and Caddy (static 239, but its data is
  kept outside `state` as a key, below).

So the pin is two numbers that NixOS already fixes. The check is still run,
because a hand-made file of another owner would break PostgreSQL's
"data directory has wrong ownership" start check or a service's read.

**The replica's free-space rule (a defect to fix before anything runs).**
`Pull` refuses unless free space is at least a full send plus the floor on
every pass, incremental or not (`internal/stateship/replica.go:254`; defaults
320 + 60 GiB, `nix/choir-state-ship.nix:198-199`). Node A, after receiving
297 GiB, and Node B after the switch (476 GiB disk, holding its frozen old
state) would both refuse every incremental pass. B1 requires the full-send
room only when the pass is a full send (`parent == "none"`).

## 2. The role is data

### 2.1 Forms weighed

| Form | Time in the window | The next deploy | A reboot | Split brain | How CI finds home |
| --- | --- | --- | --- | --- | --- |
| F1. Home named in a repository file; the switch is a commit and a deploy | a deploy is 6.8 minutes at the median and up to 25 for push-to-serving (`docs/big-picture.md:408-410`); two hosts rebuild inside the window, and a failed build strands it | consistent | consistent | during the deploy both hosts may build home; order decides | from the file |
| F2. Two prebuilt forms per host (NixOS specialisations), activated by hand (the rejected draft) | seconds | switches the host back to its default form (problem record item 1) unless the deploy learns the form | boots the default boot entry unless the default is changed (problem record, remaining error 1) | two forms can both be home if a person activates both | must read the active form |
| F3a. Both roles' units in one system; a role file on the host (`/etc/choir/role`) written by hand decides which target starts | seconds | same closure on both hosts; the role is untouched | the role unit reads the file | both files can say home: the fence is a person | the gate reports the file |
| **F3b. As F3a, but the role is carried by the state itself**: a host is home exactly when it holds the writable `<STATE>` and the claim file inside it names this host's site id at the current epoch, and no "left" marker of that epoch exists | seconds | same closure; the gate decides | the role unit re-reads the claim | made impossible in a planned switch (the old copy is read-only before the new one is writable) and refused by the gate; harmless-made by the peer check (2.3) | the gate reports the claim |
| F4. The database's `sites` home row decides | needs PostgreSQL started to read it, which is a home unit: circular | | | | |

**Chosen: F3b.** It is also the mission's own scope for station H5: "which
role a host plays (home or site) is read from a file on the host at start,
not fixed when its system is built" (mission file lines 189-195); the problem
record's belief that the role "is correctly a build-time fact" (line 49) is
what the record's own item 1 then defeats. F4 is kept as the second check:
a home vmctl whose site id is not the database's home refuses to start
(`internal/vmctl/placement_gate.go:473-481`, `SeedHome`; the test
`TestInitPlacementsSeedsItsOwnIDOnAFreshDatabaseAndRefusesAnotherSite`,
`internal/vmctl/home_site_id_test.go:50`).

### 2.2 The mechanism (station B3)

- **One system per host carries both roles.** Both hosts import
  `nix/choir-home.nix`, `nix/choir-site.nix`, `nix/choir-site-seam.nix` and
  `nix/choir-state-ship.nix` with the home module's facts set
  (`nix/choir-home.nix:28-68` lists them; Node B's are at
  `nix/node-b.nix:744-760` in the lane). `choirSite.isHome` stops being a
  build-time role: it becomes "this host can be home" (true on both).
  `choirSite.siteId` is set on both (`node-b`, `node-a`); Node B's is `null`
  today (`nix/node-b.nix:725-730` in the lane) and must change.
- **Two targets.** `choir-home.target` and `choir-site.target`, each
  `Conflicts=` the other. Every home unit (the list: section 2.4) is
  `WantedBy=` and `PartOf=` the home target, and `Requires=`/`After=`
  `choir-home-gate.service`. Timers are wanted by the home target, so they
  are inactive on a site. Site units (the relay, `go-choir-home-relay`;
  vmctl in its site form; the shipping pull, rehearsal and check timers)
  belong to the site target. Neither target is wanted by `multi-user.target`.
- **`choir-role.service`** (oneshot, at boot and on demand) reads the claim
  and starts exactly one target. It writes `/run/choir/role` (`home`, `site`,
  `quiesced`).
- **`choir-home-gate.service`** (oneshot, `RemainAfterExit`, `PartOf` the home
  target) succeeds only if all hold: `<STATE>` is mounted read-write and is a
  subvolume; `<STATE>/.choir-home.json` parses as
  `{site_id, epoch, phase: "home", from_snapshot, at}`; `site_id` equals
  `/etc/choir/site-id`; no `/var/lib/choir-role/left.json` names an epoch at
  or above it; every home key file named in the manifest exists (no key is
  ever made here, below); and the peer check (2.3) did not find the peer
  claiming a higher epoch. Otherwise it fails, loudly, and with it every unit
  that requires it, whatever started that unit (a deploy's switch, a timer, a
  person, a reboot).
- **The state mount** is declared `noauto,nofail` on both hosts and pulled in
  by `RequiresMountsFor=<STATE>` of the home units and the gate. A missing
  subvolume is a failed start, never an empty directory
  (design doc 1135-1139). PostgreSQL's setup unit would otherwise `initdb` an
  empty directory.
- **vmctl in two unit forms** sharing one binary: `go-choir-vmctl.service`
  (home environment from `nix/choir-home.nix`, `VMCTL_ROLE=home`,
  `VMCTL_SITE_ID=<own>`) and `go-choir-vmctl-site.service` (site environment,
  `VMCTL_ROLE=site`, its tunnel port), `Conflicts=` each other. The role is
  explicit in both, so the legacy rule "a site id equal to `node-b` is home"
  (`internal/vmctl/site_mode.go:61-76`) never applies. A vmctl restart leaves
  VMs running (`docs/system-map.md` section 2), but no VM survives into a role
  change here: every computer is held first (section 3, W1).
- **Tunnel addresses become per host, not per role.** Today each host's
  tunnel address is chosen by role (`localAddr = if isHome then homeAddress
  else siteAddress`, `nix/choir-site-seam.nix:94-95`), so a role swap would
  swap addresses. Each host keeps one address; the ingress listens on its
  own, the relay forwards to the peer's, and every home service's
  `CHOIR_RELAY_INGRESS_IP` (`internal/guestident/guestident.go:69-77`) is the
  host's own address. Both hosts open the ingress ports from the peer's
  address only; only the home's ingress listens.
- **Keys are never made by activation.** Today the home module's activation
  makes any key it does not find (`nix/choir-home.nix:83-100`, the HAZARD
  note), and `go-choir-postgresql-roles` makes the database password if it is
  missing (`nix/postgresql.nix:111-118`). With home's units on Node A while it
  is a site, the first switch would make fresh home keys there. In B3 a home
  key that is missing makes the gate fail; keys are made only by an explicit
  "new cloud" act.
- **The edge follows the role.** On Node B the Caddy unit is a home unit. On
  Node A, whose ports 80 and 443 belong to the other project's Caddy
  (design doc 1030-1032; `docs/problems/the-mike-site-certificate-expired-behind-the-proxy-2026-12-05.md:13-35`),
  the role unit writes the public name's site block into a file that host's
  Caddy imports by glob and reloads it; on a site the file is absent. A site
  must never route the public name to `127.0.0.1:8082-8087`: on a site those
  are the relay's ports, and the relay signs and forwards any request it
  receives, attributing it to the source address (`internal/siterelay/relay.go:252-276`).
  Whether Node A's Caddy is the NixOS module and accepts an import glob that
  matches nothing at build time is not verified: the dress rehearsal (R3)
  proves it, and owner decision D1 has the fallbacks.
- **Machine units that only make sense on home** join the home target: the
  off-host backup and its freshness check (`nix/node-b.nix:600-712` in the
  lane; problem record item 5), and the disk sweep's call to vmctl reclaim
  (`nix/node-b.nix:76`).
- **Shipping follows the role** (B1): both hosts carry the source and the
  replica machinery with one configuration; `send`, `confirm`, `manifest` and
  `reap` run only while the claim names this host (phase `home` or
  `quiesced`); `pull`, `rehearse` and `check` only on a site. The peer address
  is per host, not derived from `isHome` as today
  (`nix/choir-state-ship.nix:164-169`).

### 2.3 Split brain

- **Planned switch: impossible by order.** The old home's subvolume is set
  read-only and unmounted, and its left marker written and read back by the
  switch program over ssh, before the new home's writable copy exists
  (section 3, W6 before W7). PostgreSQL cannot write a read-only subvolume, and
  the old home's gate refuses on the marker.
- **A person skipping a step:** the switch program refuses to promote unless
  it has read the peer's left marker for this epoch. The only override is the
  unplanned case (Node B unreachable), which is not this design: it needs
  the owner to fence the lost host out of band (power it off at the provider)
  first, and is the mission's fourth acceptance item.
- **Both hosts claiming anyway** (a restored backup of the old subvolume made
  writable by hand): the gate asks the peer over the tunnel for its claim
  (a forced ssh command like the shipping keys) and refuses if the peer
  claims an equal or higher epoch; an unreachable peer does not block, so
  this is a second line, not the fence.
- **What a second home would do if all of that failed:** it has no computers
  (placements name the new home), the public name points at the new home or
  forwards to it, but its timers would act (the digest mail, Jev calls of
  front importance). That is why the fence is in the gate and the data, not in
  the target that happens to be active.

### 2.4 Home's units (from the module, not by hand)

From `systemd.services`/`timers` defined under the home condition in
`nix/choir-home.nix`, `nix/postgresql.nix`, `nix/embedder.nix` and the seam:
caddy (Node B), go-choir-auth, -proxy, -corpusd, -gateway, -maild, -vmctl
(home form), -checkpointd, -front-importance, -digest, -host-alerts (but see
B8), -cold-move-stuck, -paper-liveness-probe, -growth-meter, -disk-forecast,
-memory-meter, -embedder, -embedder-query, -goproxy, -pkgmirror,
-postgresql-roles, -home-ingress, -tunnel-db-fence and -tunnel-db-listen-check,
postgresql, searx, searx-init, and their timers. B3's evaluation test derives
this list from the evaluated system (every unit whose definition comes from a
home-conditioned block) and fails if one lacks the gate. The draft's hand
list was finding 3's complaint.

## 3. The procedure

Names: `e` is the current home epoch (the claim's `epoch`); `S_final` is the
final snapshot's identifier, issued by Node B's shipping program
(`internal/stateship/ids.go:13-16`). Times are minutes from the first
user-visible effect. Every step is run by the switch program `scripts/home-switch`
(B6), which prints each check's result and its elapsed time, and has a
`--dry-run` that runs every check that mutates nothing.

### 3.1 Before the window (no downtime)

| When | Act | Check |
| --- | --- | --- |
| T-24 h | owner lowers the TTL of the public name's and the redirect name's A (and AAAA, if any; not verified) records to 60 s | `dig` shows the TTL from two resolvers |
| T-days | keys copied host to host by the lead, once (4.3); Node A's web server storage gets the certificate; `/var/www/go-choir/frontend-current` and `/opt/go-choir` at the same commit copied to Node A (or installed by B4's site deploy); Node A's site vmctl restarted once so it reads the copied internal token | the shipping manifest is equal on the next pass; R3 passed |
| T-6 h | rehearsal on a fresh snapshot (`systemctl start stateship-rehearse` on Node A) | P5 |
| T-60 min | `home-switch preflight`: P1 to P15 | all green, printed |
| T-10 min | land freeze; switch marker `/var/lib/choir-role/switching` on both hosts (deploy gates refuse, B4); read and record each computer's tape head (sequence, digest) and the cluster's system identifier on Node B | recorded in the run's receipt |
| T-5 min | warm-up pass: `systemctl start stateship-pull` on Node A and wait | complete, under 2 min |

### 3.2 The window

| Step | Time | Act (command class) | Check that it worked | Abort path | What the world sees |
| --- | --- | --- | --- | --- | --- |
| W1 hold computers | 0:00-2:00 | home on Node B instructs Node A's site, for each of the six computers, a planned stop with marker (the site's `stop-for-restart`, `internal/vmctl/site_mode.go:185,338-345`), and records a stop floor so home's watcher does not restart it (B5); busy computers stopped busy as a deploy does for the protected classes | Node A's site reports no live Firecracker process for any of them (`LiveVMs`, `site_mode.go:91-102`); each guest wrote its marker | start them again (the restart-in-place path); trivially safe | computers answer the proxy's "not running" page; signed-out pages and sign-in still work |
| W2 stop home on Node B | 2:00-3:00 | `systemctl stop choir-home.target` (Caddy, services, timers, PostgreSQL by `PartOf`) | no home unit active (`systemctl list-units` over the derived list); no process holds a file under `<STATE>` (`fuser -m <STATE>` empty); before PostgreSQL stops, the last heads read again equal T-10 min's | `systemctl start choir-home.target`; trivially safe | the public name refuses connections |
| W3 quiesce claim | 3:00-3:15 | write `{site_id: node-b, epoch: e, phase: quiesced, at}` into `<STATE>/.choir-home.json`, `sync` | read back | rewrite phase `home` and start the target | same |
| W4 final pass | 3:15-6:15 | on Node A: `stateship pull` (incremental against the warm-up snapshot); Node B snapshots and sends `S_final`; Node A receives into staging, checks read-only and the received identifier (`replica.go:196-300`), confirms. In parallel the lead copies the files the services rewrite while running (the gateway's provider token file, which rotates; any key file the state move left outside `state`) and re-runs the manifest | exit 0; `S_final`'s time is after W3; manifest equal | Node B: phase `home`, start the target. Node A: the extra snapshot is harmless | same |
| W5 verify | 6:15-6:45 | on Node A, read-only: `S_final/.choir-home.json` says `quiesced` at epoch `e`; `pg_controldata S_final/<pg dir>` says "shut down"; the identifier equals the one Node B issued | all three | as W4 | same |
| W6 fence Node B | 6:45-7:15 | `btrfs property set <STATE> ro true`; unmount; write `/var/lib/choir-role/left.json` `{epoch: e, snapshot: S_final}`; `choir-role` on Node B now resolves `site` but starts nothing yet | the switch program reads the marker back; Node B's gate run by hand refuses | remove the marker, set `ro false`, mount, phase `home`, start: still trivial, Node A has written nothing | same |
| W7 promote on Node A | 7:15-7:45 | `btrfs subvolume snapshot <replica>/complete/S_final <top>/@state` (writable, no copy); write the claim `{site_id: node-a, epoch: e+1, phase: home, from_snapshot: S_final}`; mount `<STATE>` | `btrfs subvolume show` gives parent uuid = `S_final`'s; the claim reads back; the gate run by hand passes | unmount, delete `@state` on Node A, undo W6 | same |
| **Go/no-go** | | every check above green, read from the receipt | | | |
| W8 database on Node A (**point of no return**) | 7:45-9:00 | `choir-role` stops the site target (relay, site vmctl, pull timers) and starts the gate and PostgreSQL only; then `vmctl adopt-home node-b node-a` as a oneshot with vmctl's database credential (B6) | `pg_is_in_recovery()` false; system identifier equals the recorded one; `pg_replication_slots` empty; every computer's head equals T-10 min's; `adopt-home` prints "done" (`cmd/vmctl/adopt_home.go:75`) | from here, abort is the reverse switch (3.4) | same |
| W9 home on Node A | 9:00-11:00 | start `choir-home.target`; the role unit writes the edge file and reloads Node A's Caddy | every home unit active; vmctl logs `placements ready: site=node-a (home)` (`placement_gate.go:488`); `/health` answers through Node A's address with the public name resolved locally (`curl --resolve`) | reverse switch | same, for clients still resolving Node B |
| W10 forwarder on Node B | 11:00-11:30 | start the site-role forwarder on Node B: TCP 80 and 443 passed to Node A with a PROXY v2 header (B7) | a request through Node B's address returns Node A's build header and 200 | stop it (clients wait for DNS) | **service is back** for every client |
| W11 computers | 11:00-14:30 | home on Node A starts each held computer locally: placement epoch bumped, boot epoch above every epoch Node A's site controller used (B5) | each computer ready; its first append's receipt carries the new epoch; one model call answers | a computer that does not start is a normal start failure on home, worked like any other | computers back; a marker written at W1 is 9 to 13 minutes old at boot, under the 15-minute window, so each resumes once |
| W12 settle | 14:30-15:30 | a signed-in session (the lead's own) still valid; the front page served; tape heads advance; remove the switch markers | all | | normal |

**Budget.** 15.5 minutes for everything, 4.5 minutes of margin to 20. The
public name is down from W2 to W10: about 9 minutes. Computers are down from
W1 to W11: 11 to 14 minutes. The two slow steps are W4 (bounded by the churn
since the warm-up pass: about 17 GB a day of rewrite, design doc 1118-1119,
so a few hundred megabytes; the 64 MiB/s send rate, `nix/choir-state-ship.nix:179`,
moves that in seconds, and the rest is btrfs walking changed metadata,
which P4 measures) and W11 (the paper's boot is about 38 s plus readiness,
with stalls of 1 min 45 s seen, design doc 754). If a marker passes 15
minutes the boot is a crash boot and open work closes as interrupted, which
is safe (CLAUDE.md, Restarts).

### 3.3 What happens to the parts

- **Computers.** All six are on Node A and talk to home through the relay
  (`docs/system-map.md:46-57`). While home is unreachable a site keeps its VMs
  running and their calls fail (no lease ends them; nothing in
  `internal/vmctl/site_*.go` acts on an unreachable home). They are held
  instead (W1) because after the switch they could not continue as they are:
  a running guest's identity to home's services was a relayed pair
  (site, address) believed only from the ingress (`guestident.go:64-77`); on
  home it becomes a local guest by tap address, which home's controller must
  have assigned; its gateway bearer and tape credentials were minted for the
  site's admission. Home's reaper of unowned VM processes would treat a
  surviving site-started VM as unowned. A held computer restarted by home
  avoids all of that and costs nothing extra, since home is down anyway.
  The kernel arguments name the tap's host address, not home's
  (`internal/vmmanager/manager.go:2149-2167`, cited in design doc 163-167), and
  the per-tap NAT sends those ports to `127.0.0.1` where the relay listened and
  home's services now listen, so no guest image or argument changes. Ports
  8088 and 8089, never relayed (`docs/reference/COLD-MOVE.md:210-222`), become
  reachable again; Node A's nftables input rules must admit every tap-reachable
  port in the home form (4.4). A guest on a home host cannot reach its own
  host's 80/443 (`internal/vmmanager/guest_egress.go:17-27,49-53`): the public
  name will resolve to Node A, which is local to the guests there. Guests lived
  under that rule on Node B until 2026-12-05, so nothing core depends on the
  public address; anything added since that does would break (not verified).
  Publishing from a computer on another site is refused today
  (`guestident.go` `PublicationRefusalMessage`); with home local to the paper
  that refusal no longer applies (whether the paper's publishing currently
  goes another way was not read).
- **`adopt-home` and its guard.** It refuses while computers are placed on or
  moving to the old home, or any placement is moving, recovering or stuck
  (`internal/placement/store.go:656-670`); Node B holds none (P9), so it passes.
  It moves the home and edge roles, marks the old row `former_home`, and leaves
  the old home's row without host key or endpoint (`adopt_home.go:76-78`):
  Node B is enrolled as a site after the window (4.1) and before any computer is
  placed on it.
- **PostgreSQL.** Stopped cleanly in W2 (SIGINT, a fast shutdown with a
  checkpoint); `S_final` is checked "shut down" in W5, so the new home starts
  with no recovery. The same cluster keeps its system identifier; no slot or
  archive exists (`nix/postgresql.nix:41-74` sets neither; the seam's database
  peer stays unset, design doc 1114-1116), so nothing is neutralised.
  Sequences, indexes and extensions are the same files.
- **The file store, sessions, mail, the gateway's files, the controller's
  registry and receipts**: inside `state`, so in `S_final`. SQLite files with a
  leftover `-wal` are consistent with their database in one snapshot.
- **The full-text index** is outside `state` (design doc 1128-1133). corpusd
  opens an empty index and fills it by its catch-up
  (`internal/platform/capture_fulltext.go:158-170` and the catch-up above it);
  search is incomplete until then. The dress rehearsal measures how long; if
  over an hour, Node A seeds an index from the rehearsal before the window.
- **Keys outside `state`**: section 4.3.
- **TLS.** Caddy on Node B obtains its certificates by automatic HTTPS with no
  `tls` directive (`nix/choir-home.nix:726-815`). The certificate and the ACME
  account for both names are copied from Node B's Caddy storage into Node A's
  before the window (P12), so Node A serves at once and no issuance happens in
  the window. If Node A's Caddy does not recognise the copied storage and tries
  to issue, the forwarder (W10) delivers the challenge, and one issuance is far
  inside the certificate authority's limits; the dress rehearsal shows which
  happens. Renewal later happens on Node A by itself.
- **DNS.** The public name resolves straight to Node B with no proxy vendor or
  balancer (`docs/evidence/load-balancer-options-2026-12-05.md:17-18`). Changing
  it is the owner's act (mission file line 80). Because Node B forwards from
  W10, the change is outside the downtime and has no deadline; the owner
  changes the records after W12.
- **Mail.** maild has no SMTP listener: inbound mail reaches it as the
  provider's webhook at an HTTPS path of the public name
  (`internal/proxy/handlers.go:1162`; Caddy route, `nix/choir-home.nix:774-776`),
  and outbound goes to the provider's HTTPS API (`internal/maild/config.go:19,86-89`).
  So MX, SPF and DKIM are the provider's records and do not change, the
  sending address's reverse DNS is not ours, and Node A's address reputation
  does not arise; guests cannot send SMTP at all
  (`guest_egress.go:25`). A webhook that fails during the window is
  retried by the provider (its retry schedule not verified). The provider key
  and webhook secret live in `maild.env`, outside `state`, and are copied
  (4.3).
- **Scheduled work.** Home's timers are stopped with the target and start with
  it on Node A; checkpointd and front importance run on their interval from
  start (`nix/choir-home.nix:1282-1336`), the digest replays no missed fire
  (`:1873-1885`). The paper's source schedules are standing intents and
  survive; their in-flight occurrence resumes once with the marker or closes
  as interrupted (CLAUDE.md, Restarts). Home restarts, not computers, is the
  CLAUDE.md case of a planned restart only for the computers held in W1.

### 3.4 Aborting after the point of no return

It is the same procedure with the hosts exchanged, run as soon as the
problem is seen: hold whatever started on Node A, stop home there, quiesce
claim at `e+1`, a final send from Node A to Node B **incremental against
`S_final`** (4.2), verify, fence Node A, promote on Node B, adopt-home back
(legal: Node A's placements must first be held and the return guard of T2
must be built, or the computers are left placed on node-a and started by
Node B's instruction once Node A is a site). Node A's writes since W8 are
kept. The other way back, restarting Node B on its frozen subvolume and
discarding Node A's writes, is a loss of acknowledged data and the owner's
act only.

Because of this, no forward switch runs until R0 (section 5) has proved the
reverse incremental send on the two hosts.

## 4. After the switch

### 4.1 Node B as a site

- It runs no computer. Its `choir-site.target` runs the site vmctl, the relay
  (idle), the shipping pull, rehearsal and check, and the forwarder.
- Enrol it: its site signing key (made because `siteId` is set,
  `nix/choir-site.nix:739-772`), its row's host key id and endpoint
  (`POST /internal/vmctl/sites`, as `adopt_home.go:77` says), state active.
- "Functionally equivalent" is proved only by the return switch, which
  needs T2 (section 6). Until then Node B is the replica and a host whose
  system can take the role.

### 4.2 Shipping in the other direction, incrementally

At the moment of W8 both hosts hold `S_final`: Node B as its own read-only
snapshot (in its source snapshot directory, last confirmed, kept by
`prepareSend`'s rule of two, `internal/stateship/source.go:387-402`), Node A as
the received copy that its live state was snapshotted from. A btrfs send from
Node A with `S_final` as parent names the parent by its received identifier
(the kernel uses a parent's received uuid when it has one), and a receive on
Node B looks the parent up by received uuid and then by uuid, finding its
original. That is standard btrfs behaviour, believed and not verified on
these kernels and this btrfs-progs: R0 proves it. Today's code cannot do it:

- the replica accepts a parent only if its received uuid equals the recorded
  uuid (`replica.go:267`), which Node B's original `S_final` has not;
- the source sends only against a parent in its own record
  (`source.go:376-386`), and Node A's `S_final` is in its replica set.

B1 adds `stateship seed-source <id>` (Node A: move `complete/<id>` into the
snapshot directory by rename, which keeps both uuids, and record it confirmed)
and `stateship seed-replica <id>` (Node B: move its snapshot into
`complete/` by rename and record it as seeded, accepted as a parent when its
own uuid matches). Both directories must be on the one filesystem with
`<STATE>` (P1). The first reverse pass is then the churn since the switch.
If it falls back to a full send, that is about 80 minutes at 64 MiB/s, during
which Node B's newest copy is `S_final` itself: a known gap, not a loss.

Node A's older received snapshots (the six four-hourly and three daily of
Node B's state, `nix/choir-state-ship.nix:200-201`) stay until D6.

### 4.3 Keys and secrets outside the subvolume

From `hostSecretPaths` (`nix/choir-home.nix:407-437`), the home module's list
of what a machine taking over an existing home must already hold
(`:59-68`), and the HAZARD list (`:83-100`):

| What | Copied | Notes |
| --- | --- | --- |
| `secrets/`: internal service token and header, issuer token, owner-act pair, home instruction pair, forwarding pair, escrow KEK, database password, the delegate token | once, before | the internal token collides with the one Node A's site made (`nix/choir-site.nix:715-736`): the copy wins and the site vmctl is restarted once |
| `auth-signing/`: sign-in key, email-code key, `demo/` | once, before | existing access tokens stay valid |
| the platform signing key and the sealed escrow key (moved out of the file store by the state move, design doc 1132-1133) | once, before | the escrow script refuses a fresh KEK beside a sealed key (`:83-100`); the dress rehearsal proves corpusd opens it |
| `gateway-provider.env`, `maild.env`, `searxng.env`, `unit-env/` | once, before | |
| the gateway's provider token file and its identities file (`hostSecretPaths` `codexAuth`, `gatewayIdentities`), if the state move leaves them outside `state` | before **and again in W4** | the gateway rewrites them by rename while running; a refresh token used after the first copy invalidates it |
| Caddy's storage for both names | once, before | P12 |
| never copied | | each host's tunnel key, site signing key, shipping keys, Node B's backup keys, machine id |

The copy is the lead's: a pipe from one host's `tar` to the other's over
ssh, never written off the hosts, never through a repository, CI or a chat.
The comparison is the shipping manifest (name, sha256, numeric owner, mode,
never content; `internal/stateship/manifest.go`), which the replica compares
every pass. It walks each key directory whole, so B1 must let a label exclude
per-host subdirectories (`secrets/tunnel`, `secrets/stateship`,
`secrets/offhost-backup`) or the layout must separate them.

### 4.4 What Node A's private configuration must contain

It cannot be read from here; the switch program's preflight checks what it
can from the running host.

1. The go-choir input at home's commit (as the follow already does,
   `ci.yml:1679-1690`) and nixpkgs that follows go-choir's, so that
   PostgreSQL, glibc, the kernel and Firecracker are the same store paths (P3).
2. Imports of `choir-site.nix`, `choir-home.nix`, `choir-site-seam.nix`,
   `choir-state-ship.nix` and B3's role module, B4's deploy channel, B7's
   forwarder; the kernel and Firecracker pins it has today.
3. `choirSite.siteId = "node-a"`; every `choirHome.*` fact with Node A's
   numbers (`nix/choir-home.nix:37-47`); a guest resolver unit and port; log
   retention and the log-age job (asserted by the home module, `:48-55`).
4. The `<STATE>` mount (`subvol=@state`, `noauto,nofail`, compression as on
   Node B), the replica root on the same filesystem, btrfs-progs 5.18 or
   newer (`docs/reference/STATE-SHIP.md:25-27`).
5. Shipping options with the same key labels as Node B, PostgreSQL uid/gid
   71, the SQLite directories, an alert service (B8), Node B's three public
   keys.
6. The public names' site block imported into its Caddy from the role's file
   (B3), and Node B's public address admitted to send PROXY headers on 80/443
   (B7).
7. nftables: guest taps to `127.0.0.1` at every tap-reachable port, not only
   the relay's five (`docs/reference/COLD-MOVE.md:638-642` names the relay's).
8. The CI deploy account with the gate as its forced command, and the
   program that builds Node A's own system for a given commit, callable by
   the deploy program (B4).
9. No other user at uid or gid 71.

## 5. Rehearsal before the switch, without downtime

| # | What | Proves | Not proved |
| --- | --- | --- | --- |
| R0 | On scratch subvolumes: make one on Node B, send it full to Node A, snapshot it writable there, change it, snapshot read-only, send that back to Node B with the first as parent, through the real `stateship` seed commands | the reverse incremental of 4.2 on these kernels and tools | the size |
| R1 | The shipping rehearsal (`docs/reference/STATE-SHIP.md:65-90`) on a snapshot under 6 h old | the copy recovers, the rows' references are present | the services |
| R2 | `home-switch --dry-run`, timed: every check of P1-P15 and W1-W12 that mutates nothing (manifest, heads, `pg_controldata` on the newest received snapshot, `btrfs subvolume snapshot` of it to a scratch name and delete, the forwarder's config test, `dig`) | the program and its timings | the mutations |
| R3 | **Dress rehearsal on Node A**: a writable snapshot of the newest received one, mounted at `<STATE>` inside a private mount namespace, in the rehearsal's no-route network namespace (`nix/choir-state-ship.nix:220`), keys bind-mounted read-only; run PostgreSQL, corpusd, auth, the gateway, maild and the proxy as transient units built from the evaluated home units' command lines and environments, and Node A's Caddy with the public name's block on a test port. Never vmctl: a home vmctl would try to reattach, start or reap VMs on the host and could kill Node A's running computers | the copied keys open the sealed escrow key and sign; every service starts on Node A's configuration and files; their memory on Node A (P10); corpusd's index catch-up time; the certificate is served from the copied storage | the controller; the network paths; the edge file's reload |

**Claims to enter in the calibration ledger before the window** (the lead
enters them; outcomes are outside the author's hand):

- R0 succeeds as an incremental (not full) receive on the first attempt:
  p = 0.75, settled by its log, by the day B1 lands.
- R3 brings every listed service to healthy: p = 0.55, settled by its
  receipt.
- The switch: the public name is down for at most 15 minutes (first refused
  probe to first 200 from an outside probe every 5 s), every computer is back
  within 20 minutes of W1, every computer's tape head after W8 equals the one
  recorded at T-10 min, and no abort: p = 0.5 (the mover showed four defects on
  real hosts in one day, `docs/problems/home-could-not-start-a-computer-that-came-back-2026-12-05.md`),
  settled by the probe log and the receipt the day of the window.

## 6. The build list

| # | Station | Scope (files) | Class | Needs | Status |
| --- | --- | --- | --- | --- | --- |
| B0 | Home's module applies only on a home; facts are options | `nix/choir-home.nix`, `nix/node-b.nix`, `nix/postgresql.nix`, `nix/choir-site-seam.nix` | red | | **built**: 31b0b16ee, landed on main during this reading |
| B1 | Shipping, finished | `internal/stateship/` (free-space rule only for full sends; manifest exclusions; role read at run time; `seed-source`, `seed-replica`; a `verify-final <id> <epoch>` reading the quiesce claim and `pg_controldata`), `nix/choir-state-ship.nix` (one configuration with both machineries; per-host peer address; rehearsal PostgreSQL = home's package) | red | | **in lane `state-ship`**, WIP, never run on a host |
| B2 | The state move on Node B | the host's mount, every unit's paths into `<STATE>`, the three key files out of the file store; Node A's mount layout | red | B1's paths | not built; window pre-approved |
| B3 | The role is data | a role module (`choir-role`, the gate, the two targets, the claim and left marker), `nix/choir-home.nix` (units into the target, keys never made by activation, edge file), `nix/choir-site.nix` (vmctl's two forms), `nix/choir-site-seam.nix` (per-host addresses), `nix/node-b.nix` (`siteId`, machine units bound to home), an evaluation test that every home unit requires the gate | red, two seats | B0 | not built |
| B4 | The deploy finds home | `.github/workflows/ci.yml` (ask both hosts' gates for their role; exactly one `home`, else refuse; deploy home, then the other runs the same program, which on a site only switches its system and installs home's artifacts: service pointers, frontend), `.github/scripts/node-b-ci-deploy` (build the host's own system through a host hook instead of `.#nixosConfigurations.go-choir-b`, line 309; refuse while a switch marker exists), `scripts/node-b-ci-gate` (receipt carries the role) | red | B3 | not built |
| B5 | Holding and taking over computers | `internal/vmctl/` (a home act that holds every placed computer: `stop-for-restart` plus a stop floor the watcher honours; home's first start on a host whose site controller ran them: boot epoch above the site's state file, placement epoch bumped, stale relayed-guest rows cleared) | red, two seats | | not built; the boot-epoch rule mirrors the fix in `home-could-not-start-a-computer-that-came-back-2026-12-05.md` |
| B6 | The switch program | `scripts/home-switch` (steps of section 3 with checks, receipts, `--dry-run`), an `adopt-home` oneshot unit with vmctl's database credential | red | B1, B3, B5, B7 | not built |
| B7 | The forwarder | a site-role unit on a host whose 80/443 are not shared: TCP pass-through to home's public address with a PROXY v2 header (HAProxy in TCP mode is in nixpkgs) | red | B3 | not built |
| B8 | Alerts from the non-home host | home's alert sweep reads the peer's failed units through a forced ssh command and mails them (the replica requires an alert service, `nix/choir-state-ship.nix:221-231`; a site has no mail of its own) | orange | B3 | not built |
| B9 | Dress rehearsal script | `scripts/home-rehearse` (R3) | yellow | B2 | not built |
| T2 | The return | `adopt-home`'s guard becomes "no live realization, nothing moving" with every computer held; a site's first start after being home takes boot epochs above home's registry | red, two seats | B5 | not built; needed before the return switch, not before the forward one |

**Parallel:** B1, B3, B5, B7 and B8 touch different files and run in
parallel lanes; B2 after B1's paths are fixed; B4 after B3; B6 last; T2 after
B5. **The lead's hand work:** Node A's private configuration (4.4); the key
copy and Caddy storage copy; measurements P10 and P11; R0 to R3; the window.
**The owner's:** the TTL a day before, the DNS records after.

**Size:** B1 a day; B3 two days (the largest); B2, B4, B5 a day each; B6, B7,
B8 half a day each. With parallel lanes, three to five days to the window.

## 7. What could make this unsound, hardest first

1. **Split brain.** Answered by order and data (2.3): the old copy is
   read-only and marked left before the new one is writable; the gate refuses
   on the marker and on a peer claiming a higher epoch; vmctl refuses a site id
   that is not the database's home. Residual: a person who makes the frozen
   subvolume writable and removes the marker by hand. Not answered beyond the
   peer check.
2. **The takeover of running computers.** A boot epoch reused by home after the
   site used it repeats a credential idempotency key (the 2026-12-05 defect).
   B5 takes the epoch above the site's record and W1 makes sure no site VM
   survives (W1's check), so home's reaper has nothing to kill.
3. **The reverse send falls back to full or is refused.** Answered by R0 before
   any window; the fallback is 80 minutes with no loss (4.2).
4. **A partial final send.** The replica moves a snapshot into its complete set
   only after the receive and the sender exit zero and the subvolume is
   read-only with the announced identifier (`replica.go:196-300`); W5 reads the
   quiesce claim inside it.
5. **Promotion from the wrong snapshot.** W5 requires the quiesce claim at epoch
   `e` inside the snapshot, a time after W3, the identifier Node B issued, and a
   cleanly shut down cluster. An earlier snapshot has phase `home`.
6. **Node A cannot carry home** (memory, P10; disk, P11). Measured before;
   the free-space defect is fixed in B1.
7. **A key made fresh on Node A.** Today's activation would make one (the
   HAZARD); B3 removes generation from activation and the gate refuses a missing
   key; the manifest compares every pass; R3 opens the sealed key.
8. **PostgreSQL refuses its data directory or reads it wrongly**: owner (P2:
   uid 71 static), version or glibc collation (P3: same store paths; a different
   glibc can silently reorder text indexes). P3 is the reason Node A must follow
   this repository's nixpkgs.
9. **A deploy landing mid-switch.** The land freeze, plus the switch marker that
   makes both gates refuse (B4). Today nothing on the hosts refuses: until B4
   lands, the freeze is the only guard, and a push would be refused by nothing.
10. **DNS and certificates.** The forwarder takes the DNS change out of the
    window; the copied certificate avoids issuance; a fallback issuance is one
    certificate. If Node A's Caddy cannot import the role's file, D1's
    fallbacks apply.
11. **Tokens and routes pinned to the old home.** Guests name the tap's host
    address, not home's; bearer and tape credentials are minted per boot; the
    proxy routes by placement. The relay's ingress address becomes per host
    (B3). Nothing in a guest names Node B.
12. **The return blocked by the guard.** Yes, today. T2, or the computers left
    placed and started by instruction; the forward switch does not wait for it.
13. **Node A's private configuration drifting from this repository.** The
    preflight compares the evaluated store paths of PostgreSQL, the kernel,
    Firecracker and every home unit's command line (from `systemctl show`) on
    both hosts, and refuses on a difference other than the host facts.
14. **The search index.** Rebuilt by catch-up on Node A; measured in R3.

## 8. Decisions for the owner

Each has the default the work proceeds on.

- **D1. The edge on Node A.** Its 80/443 belong to the other project's Caddy.
  Options: that one Caddy also serves the public names from the role's file
  (no cost); a second public address on Node A for Choir's own Caddy (money);
  an inner Caddy of Choir's behind the other one (more parts). **Default: the
  one Caddy**, proved by R3.
- **D2. DNS.** Options: the owner changes the records by hand after W12; the
  lead does it with the owner's provider credential. **Default: the owner by
  hand**, TTL lowered to 60 s a day before. A movable provider address instead
  of DNS costs money; **default: no**.
- **D3. The forwarder's life.** Options: permanent while Node B is a site; 48
  hours. **Default: permanent** (it makes Node B's address a second door to
  home at no cost). On the return switch Node A's 80/443 are shared, so a
  forwarder there needs name-based TCP routing; **default: the return relies on
  the 60 s TTL**.
- **D4. The window.** **Default: the lead picks a time outside P14 once R0 to R3
  pass, under the ruling of 2026-12-06, and announces it; no second ask.**
- **D5. The nightly off-host backup.** It backs up home to Node A, which will
  be home. Options: stop it with the role and rely on the replica's history
  (six four-hourly, three daily snapshots on Node B) and the owner's external
  disk; build a home-side backup to Node B. **Default: stop it with the role;
  keep its repository on Node A untouched** (deleting it is the owner's act,
  owner ruling of 2026-12-06, mission file line 277-278).
- **D6. Node B's frozen subvolume and Node A's received history.** **Default:
  keep both until the first reverse pass is confirmed, a rehearsal passes on
  Node B, and seven days pass; delete only on the owner's word.**
- **D7. The return switch.** **Default: after T2, in a window under the same
  ruling, within a week of the forward switch**; that drill is the proof of
  "functionally equivalent".
- **D8. The provider token file the gateway rotates.** Options: copy it in the
  window (W4); move it into `state`. **Default: copy in W4**; B2 may move it.

## Not verified

- Node A's private configuration: its web server form, firewall, flake inputs,
  free memory and disk now, and the follow program's interface.
- btrfs's reverse parent lookup on these kernels (R0).
- Whether NixOS's Caddy validation accepts an import glob that matches nothing,
  and whether Node A's Caddy loads storage copied from Node B (R3).
- Whether a `-wal` file is left by any service at stop (harmless either way).
- The webhook provider's retry schedule; whether the public names have AAAA
  records.
- The duration of corpusd's index catch-up and of an incremental pass on the
  real state (R3, P4).
