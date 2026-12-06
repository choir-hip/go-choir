# Multi-host: more server hosts, the Mac as a host, and deploys with no downtime

Standing: undecided | kind: wanted | settled-by: nothing yet; one agent's reading of the code at origin/main 0e055819e on 2026-12-02; the owner answered its decisions the same day (section "The owner's rulings of 2026-12-02"); not reviewed by a panel | note: section 8 holds the owner's decisions with the defaults the work proceeds on

Nothing in this document is built unless a line says so and names the file
that shows it. It builds on [the resource fabric](resource-fabric-2026-10-31.md)
(the owner accepted its site model on 2026-10-31) and does not compete with
it. It revises [the service kind](service-vm-kind-2026-11-28.md) and takes
over that document's section on a second host.

## The owner's words this design is held to

- 2026-12-02: "Yes multihost goes before app work."
- 2026-12-01: "maybe we should accelerate multi host, both additional server
  hosts and also Mac workstation host. Since this will enable zero downtime
  deployments. Note we do have a load balancer running on ovh already."
- On deploys: "our goal is to eventually, when our infra enables it, have
  zero downtime deploys. How can we achieve this? Is it possible with 2
  nodes? Or do we need more?"
- 2026-12-01: "We do want to have computers moving between hosts, but this
  isn't the immediate priority. We just need to think about codesign for
  that, and for desktop (macOS, windows, Linux) hosts. Again, not
  immediately important but should design for future proof. And remember it
  won't take months at agentic speed to engineer this."
- 2026-12-01, on Node A: "We can stop anything on node a to accelerate the
  cutover"; on Mike's workstations: "The workstations on Mike should be
  maintained and migrated over. They do have somewhat valuable data.
  Important to show continuity as proof of successful migration."
- 2026-12-01: "Mac never sleeps so I think it's fine if signing key for
  deploys is only on it"; "The vault is key infra. Choir needs that too
  anyway. Both vaults."
- 2026-12-01, on the service kind: "I don't think we should run the lander on
  node b. Not if we don't have to. Also we don't need to support user apps
  now, just make it correctly abstracted for such capabilities to come later
  seamlessly."
- 2026-12-01: "The long term Mike design is as an appagent inside a choir
  computer."

What the owner said about the load balancer (in the session, not yet in any
file): an OVH load balancer exists and is healthy but unused; its 443 farm is
TCP passthrough with Node A active and Node B inactive; choir.news resolves
straight to Node B; both servers are in the same data centre.

## The owner's rulings of 2026-12-02 on this design

| On | Said | Read as (the lead's) |
| --- | --- | --- |
| Node A's role (D1) | "Site now, independent later. I think ultimate design splits host out from VMs. But what do you think and suggest? Opportunity here for improvement not just continuity" | Node A is a site of the one cloud now. The design separates the home (the services) from sites (hosts that only run computers), and makes the seam between them uniform, so the home can later move, be replicated or stand apart (section 1.1) |
| The goal | "we can move the running VMs from node b to node a without service disruption"; "Cold move first, warm move next" | the cold move (M5), then the warm move (W1, section 3.1); both are pauses held at the proxy, not zero |
| Tonight's scope | the drill computer there and back, then "Move them all one by one", the owner's primary account last | every owner computer except the paper tonight, after the drill passes; the primary account last; the paper after the owner has seen the others (section 7.1) |
| Node A's disk (D6) | approved deleting the 364 GiB of Mike workstation undo snapshots | done by the lead the same day (94 subvolumes); space no longer holds back a home standby, which still waits |
| The Mac (D4) | "Design for it, build after" | A1 stays after the server work |
| Mike's workstations (D5) | keep as they are | no change tonight |
| Authority | the lead may switch Node A's system as stations need and reports each switch; avoid 02:30 to 03:00 UTC; a reboot of Node A to align its kernel is allowed | station N0 |

Measured by the lead on 2026-12-02: both hosts are Intel Xeon E-2236 with 12
threads and identical CPU flag sets; kernels differ (Node A 6.18.37, Node B
6.18.57); Node B's network cards are 1 Gbit/s, Node A's 10 Gbit/s; the round
trip between them is 0.27 ms; Firecracker v1.17.0 on Node B; the running
computers' resident memory about 1.4, 2.0 and 5.8 GiB; their data images on
disk 0.6 to 18 GiB, the paper's 75 GiB. Node A's config is in the private
repository `choir-hip/node-a-config`.

## Frame changes, before the design

**What is a host?** The ontology has one word: "the NixOS machine or host
cluster running infrastructure services" (`docs/computer-ontology.md:37`).
Node B today does three different jobs under that word: it is the **home**
(PostgreSQL `control` and `graph`, corpusd's head compare-and-swap, the tape
and file stores, key escrow, auth's sessions, mail, the gateway), it is a
**site** that runs VMs, and it is the **edge** where TLS ends. The fabric
already separates home and site (`resource-fabric-2026-10-31.md`, section 0,
rule 2). Splitting the three changed the design: Node A has to become a site
and an edge, not a second home. That removes a second PostgreSQL, a second
account system and a second tape authority from the minimum.

**What would make the problem disappear?** Most of today's deploy
interruption has nothing to do with the number of hosts. A host deploy
restarts auth, maild, corpusd and proxy whether or not they changed
(`.github/scripts/node-b-ci-deploy:474-479`); the proxy's 10-second graceful
stop gave five 502s on 2026-10-14; the gateway's drain refuses model calls
for 2 min 39 s, and up to 11 min
(`docs/archive/reports/l1-deploy-without-site-outage-design-2026-10-14.md:95-129`).
Each of these is fixed on one host. And because every committed event is
already compare-and-swapped at the home before the guest finalizes it
(`docs/computer-ontology.md`, "The tape"), a lost site loses no committed
event. Guest disks do not need replicating for safety; they can be rebuilt.
This changed the order: one-host fixes first, in parallel with the site work.

**Physical bounds.** Node A and Node B: 12 cores and 31 GiB each; Node B's
disk 476 GiB, Node A's 953 GiB at 84% used
(`docs/evidence/infrastructure-start-facts-2026-11-28.md`, first pass). The
link between them is not measured in this repository. A real user's
computer holds 0.5 to 2 GB; the owner's hold 12 to 87 GB; the paper's store
was 49.7 GiB on 2026-11-23 and grows about 2 GiB a day
(`docs/system-map.md`, sections 2 and 3). At 1 Gbit/s (about 110 MB/s), 2 GB
copies in about 20 s and 50 GiB in about 8 minutes; at 10 Gbit/s, a tenth of
that. A memory snapshot is bound to the host's CPU, kernel, Firecracker
version, launch config, disk identity and tap subnet
(`internal/vmmanager/snapshot.go:88-136,185-252`;
`internal/vmmanager/manager.go:732-735`), so it cannot resume after a copy as
built: the check falls back to a cold boot. The Mac the lead works on, read
on 2026-12-02, is an M1 iMac with 16 GB, 8 cores and 203 GiB free. Apple's
nested virtualization needs M3 or later, so Firecracker cannot run nested on
it (`docs/reports/desktop-sync-and-local-vms-2026-10-14.md:434`). This
changed three things: the first move cold-boots and the warm move needs
those bindings made equal or relaxed (section 3.1); a disk moves by pre-copy
then a small final copy; the paper never goes to the Mac. The lead's
measurements (above) later showed identical CPUs and different kernels.

**Can one mechanism do several jobs?** Yes. vmctl already rebuilds a computer
onto a fresh disk: `POST /internal/vmctl/computers/{id}/cold-recover` fences,
stops, stages a new image, boots it in replay-only mode from the sealed
snapshot, the tape tail and the escrowed key, verifies and publishes
(`internal/vmctl/cold_recover.go`; route at `internal/vmctl/handlers.go:1471`;
the fencing token at `cold_recover.go:33-40`). A deploy refresh is a planned
stop and start on the same site with a guest-written marker
(`internal/vmctl/deploy_refresh.go:23-39`;
`internal/agentcore/planned_restart.go:20-37`). The nightly backup already
takes reflink clones of `data.img` while the guest runs
(`scripts/off-host-backup.sh:279-299`). So **a move is a planned refresh
whose target is another site**, with the disk carried by the backup's clone
or rebuilt by cold-recover. Restoring a lost site is the same move with no
marker. A fork is the same disk transfer with a new identity minted. No
"migration subsystem" is added.

## 1. What a host is, and what a computer is across hosts

The ontology stays. A computer is its `ComputerID`, its canonical event
chain and its other ledgers; a **realization** is replaceable machine state
(`docs/computer-ontology.md`, "Naming Rules"). Moving a computer is replacing
its realization with one on another machine. The ontology already allows
that: "A realization may be replaced without changing `ComputerID`".

This design adds four terms. Each is from the fabric except the last.

| Term | Meaning | Today |
| --- | --- | --- |
| **site** | a machine with a Choir host process that runs realizations and service VMs | Node B only; not a thing in code |
| **home** | the site that holds a cloud's control database, head compare-and-swap, tape, file store, key escrow, sessions, mail and gateway | Node B, implicitly |
| **edge** | a site that ends TLS for choir.news and runs the proxy | Node B only |
| **placement** | the record that names the one site allowed to run a computer's realization, with an epoch | not built: `VMOwnership` has no host field (`internal/vmctl/ownership.go:92-214`) |

A site's role is data in its site record, not a different program. Node B is
home, site and edge. Node A becomes site and edge. The Mac becomes a site
only: it is behind NAT, so it makes an outbound session to the home and is
never dialled (fabric, section 1.3).

**What this adds to the fabric.** The fabric's modes are E (leaves on a
workstation, writer on the server) and L (the workstation writes the tape).
This design adds a third, **R: a remote realization**. The VM runs on another
site and the tape is still compare-and-swapped at the home. A server site
like Node A only ever uses R. The Mac starts with R, which needs no local
tape store and no checkout. L is later, and R deforms into it: L moves the
compare-and-swap to the workstation, and nothing in R has to be undone.

### 1.1 The seam between home and site

The owner: "I think ultimate design splits host out from VMs ... Opportunity
here for improvement not just continuity." The improvement: a computer
reaches the home's services the same way whichever site runs it.

Today the seam is implicit. The guest's kernel arguments name each host
service at the tap's host address (`choir.gateway_url=http://<tap host>:8084`,
and 8082, 8083, 8086, 8087; `internal/vmmanager/manager.go:2149-2167`), and
whatever listens there on Node B is the service itself. So "the host I am on"
and "the home" are the same thing.

The seam made explicit is **the home relay**: one process on every site that
listens at those five tap-host ports and forwards to the home by name. The
guest's arguments and image do not change. On Node A it forwards over the
tunnel (station N2, tonight). On Node B it forwards to the local services
(station H0, after tonight, so tonight's build does not grow). Once every
site goes through the relay, the home is an address the relays are given,
and it can move to its own machine, be replicated, or fail over without any
guest knowing. The same split holds for vmctl: the placer is the home's
role; booting VMs is a site's (station N1 adds site mode).

**What a host is not:** a computer's identity, a route, or a writer of
anyone's tape. A guest proposes appends; the home admits them (fabric,
section 2.1).

## 2. The control plane

### 2.1 The records

Both live in PostgreSQL `control` on the home, beside the route slots that
are already there (`computer_version_route_slots`,
`internal/routeledger/sql_ledger.go:28`).

```text
sites       (site_id, host_key_id, class, roles {home, site, edge}, arch,
             backend, capacity, last_heartbeat, state {joining, active,
             draining, unreachable, lost, retired})
placements  (computer_id | service_name, site_id, epoch, state {placed,
             moving, recovering}, target_site_id, reason, updated_at)
```

`sites` is the fabric's site record (section 1.1) cut to what servers and the
Mac need now; local models, capabilities and grants join it later without a
change of shape. Each existing computer row is placed on `node-b` at epoch 1
by the landing that adds the table. That is data, not a switch.

### 2.2 The single writer

**The placer is the home's vmctl, and only it writes `placements`.** Every
write is a compare-and-swap on `epoch`. It moves a computer only for one of
these reasons:

- a new computer is admitted (placed where it fits);
- the owner asks to move a computer (an owner act through the product API);
- the deploy drains a site (an operator act in the deploy program);
- the owner declares a site lost (an owner act; section 2.4).

No other process writes placement. A site's own vmctl reads its placements
and boots only what names it at the current epoch.

**The fence is in three places that already exist or are already designed:**

1. **corpusd's head compare-and-swap** gains the placement epoch and site id
   as a precondition. A realization on a stale epoch has its next append
   refused. This is the fabric's `writer_epoch` in the head receipt
   (fabric, section 8.1, item 3).
2. **Key escrow** releases a computer's private key only to the site its
   current placement names, authenticated by that site's host key. Today
   the cold-recover path already takes the key from custodian escrow at boot
   (`internal/vmctl/cold_recover.go:566-568`); the wraps are in
   `computer_key_escrows` (`internal/platform/store.go:81`).
3. **The gateway** mints a computer's model token only for a realization
   bound to its current placement.

So even a site that never hears it has been fenced cannot write the tape,
read private artifacts or call a model.

### 2.3 Joining and leaving

**Join.** The host's NixOS config (from the private repository for Node A)
installs the site module. The host generates its host key. The owner enrols
it: the public key and class are written into `sites` at the home. For the
Mac, enrolment needs a passkey session (fabric, section 8.2). The site starts
in `joining` and becomes `active` after the home has seen a heartbeat and the
site's boot of the drill computer has passed (station M5).

**Leave.** The operator sets `draining`. The placer moves every placed
computer and service off by planned moves (section 3). The site becomes
`retired` when it holds no placement. Its disks are wiped only by an owner
act.

### 2.4 When a host is unreachable

Two server sites cannot tell a dead host from a cut link. So **nothing moves
automatically**. That is the price of having no third vote.

- **A site the home cannot reach** is marked `unreachable` after its
  heartbeats stop (proposed: 3 missed beats of 10 s). The proxy answers its
  computers with a 503 and a page that says the computer is on a host that
  is not answering. Nothing is rebuilt.
- **The owner declares it lost** (an act from the phone or the command).
  The placer bumps each of its computers' epochs and runs cold-recover for
  each on another site, from the home's state. What is lost: nothing on the
  tape; file writes since the last sync to the file store (every two
  minutes, `docs/computer-ontology.md`, "The tape"); in-guest state that was
  never on the tape (the portability inventory lists it:
  `docs/evidence/portability-inventory-and-verification-2026-10-28.md:30-86`,
  partly stale since the cutover and re-checked by the M5 builder). Every
  open obligation closes as "interrupted by a restart": a markerless boot
  is a crash.
- **When a lost site comes back**, its vmctl reads its placements, finds the
  epochs moved, and stops those VMs before anything else. If it did not,
  the three fences refuse it.
- **The home unreachable** is different: every site's computers stop
  appending and calling models, and a second edge cannot check a session.
  The home is a single point of failure until the home standby exists
  (station H2), and it fails over automatically only with a third vote
  (decision D3).

## 3. Data: what moves when a computer moves

| Part | Moves? | How |
| --- | --- | --- |
| Tape, receipts, heads, route slot, escrow wraps, sealed snapshots, file store | no | they are at the home already |
| `data.img` (the guest store `state.db`, actor recovery log, local files) | yes | a reflink clone copied while the guest runs, then a second clone after a planned stop, copying only the 4 MiB blocks that differ |
| Memory snapshot | no in the cold move; yes in the warm move | the cold move cold-boots; the warm move copies it under the conditions of section 3.1 |
| Root image and release | no | the target has the release's image for its own architecture, or fetches it before the move starts |
| Private key | no | released by escrow to the new placement at boot |
| Gateway token, credential envelope, signer keys | no | minted again for the new realization, as on every restore (`portability-inventory...:84-85`) |
| Entries in the per-computer vault (not built) | no | keyed by ComputerID, released only to the current placement |
| Memory of a running turn | no | the planned-restart marker resumes it once; the in-flight model call is made again |

**The move, step by step** (a planned move of computer C from site S to T):

1. The placer checks T admits C (trust class, then memory and disk, through
   T's own admission). It sets the placement to `moving` with target T. The
   epoch does not change yet.
2. S takes a reflink clone of C's `data.img` and streams it to T. C keeps
   running. For a 2 GB computer this is seconds; for the paper, minutes.
3. S asks C's guest for a planned restart (the existing deploy-refresh call,
   which writes the marker and answers 409 when busy). Busy means wait, as
   in a deploy. The protected classes may be moved busy, never mid
   self-development apply or with a live engineering capsule (CLAUDE.md,
   Restarts).
4. S stops C, takes a second clone and sends the changed blocks to T.
5. The placer swaps the placement to T at epoch + 1. From this instant S's
   appends would be refused.
6. T boots C cold from the copied disk with the new epoch. The guest finds
   its marker and resumes once.
7. The proxy routes C to T (section 4). S keeps its last clone until T's
   continuity proof passes, then deletes it.

### 3.1 The warm move

The owner chose "Cold move first, warm move next". The warm move carries the
running memory, so the guest continues instead of booting.

1. Pre-copy the disk while the computer runs, as in the cold move.
2. Reserve the same tap subnet and address on the target. Guest memory holds
   its IP and MAC (`internal/vmmanager/manager.go:732-735`).
3. Pause the VM. Snapshot its memory. Copy the memory file (sparse,
   compressed) and the disk's changed blocks.
4. Swap the epoch. Restore on the target and resume.

Conditions: the same kernel and Firecracker on both hosts (station N0); the
same CPU (measured identical); the disk-identity check changed from inode
and device to a generation id written in `meta.json` and the image; the
subnet reserved at the target. Any failed check falls back to the cold move.

**The pause, from the numbers.** The copy goes out through Node B's 1 Gbit/s
card, about 110 MB/s. Copying only resident memory uncompressed: about 13 s
for 1.4 GiB, 19 s for 2.0 GiB and 55 s for 5.8 GiB, plus the snapshot write,
the disk delta and a resume (287 ms to about 1 s seen,
`docs/system-map.md`, section 2). Compression and skipping zero pages should
cut this; W1 measures it. A later form takes a full snapshot ahead and
copies only pages dirtied since (diff snapshots exist: 503 MB of an 8.6 GB
image in 1.6 s, `docs/evidence/switch-audit-2026-11-03.md:458`), bringing
the pause near the dirty set. It is a pause, not zero.

**During the pause** the placement is `moving` and the proxy holds the
computer's requests (up to 60 s), then forwards to the target.

**What breaks anyway.** The guest's open TCP connections to the home
services were made through Node B's tap; on the target they no longer exist
and reset when the guest resumes. These are the appender's requests to
corpusd, model streams through the gateway, and any long poll. They recover
as they recover from a service restart today: the appender retries an
append that has no receipt; a model call in flight fails and is retried by
its caller or ends the turn's step (W1 tests which). Clients' WebSockets to
the computer are reconnected by the client. The guest's clock jumps by the
pause.

**Across architectures** (a server to the Mac): the same steps. `data.img`
is a filesystem image and SQLite is architecture-neutral, so the disk
moves. The root image is the aarch64 build of the same release
(`.github/workflows/guest-aarch64.yml` builds one today; it is not deployed).
If the copy is not possible (the source site is lost), T builds the disk by
cold-recover instead.

**The continuity proof** (the owner's "continuity as proof"), recorded as a
receipt for every move:

- before step 3 and after step 6: the home's head (sequence and digest) for
  C; equal, or advanced only by the move's own events;
- the guest store's witness after boot, compared with the witness at the
  stop (the rematerialize proof already compares witnesses,
  `docs/system-map.md`, section 3);
- the file root's digest at the home, equal;
- exactly one marker consumed and no obligation closed as interrupted;
- the first append after the move carries the new epoch and site in its
  receipt.

For Mike's three workstations, which are not Choir computers and have no
tape: a manifest of every file's path, size and SHA-256 on the home disk
before and after, equal; and Mike's database tables and row counts before
and after, equal (Mike's backup already checks table counts, 75 tables on
2026-12-01, `infrastructure-start-facts-2026-11-28.md`).

## 4. The edge

### 4.1 How a request reaches the right host

Any edge can serve any request. The proxy already asks vmctl where a computer
is (`ResolveDesktopContext`, `internal/proxy/handlers.go:1356`) and gets a
guest URL on a host-local tap address (`internal/vmmanager/manager.go:673-682,1190`).
With placements, the proxy asks the home's vmctl, and:

- if the computer is on this site, it forwards to the tap address as today;
- if it is on another server site, it forwards to that site's proxy over the
  link between hosts (a WireGuard tunnel between servers; no cost), with the
  identity headers it alone sets and a host-key signature that the far proxy
  checks;
- if it is on the Mac, it forwards over the Mac's outbound session at the
  home (fabric, section 1.3);
- if the site is unreachable, it answers 503 with a plain page;
- if the computer is moving, it holds the request (proposed: up to 60 s)
  and then forwards to the new site.

The guest's own calls to host services go the other way. Today the kernel
arguments point them at the host's tap address
(`internal/vmmanager/manager.go:2149-2167`). On a site that is not the home,
a relay listens at those same ports and forwards to the home over the link,
so the guest image does not change.

**Sessions.** Sessions and API keys are in a SQLite file on Node B
(`AUTH_DB_PATH`, `nix/node-b.nix:1031,1040`), which the proxy reads directly
(`:1108`). A second edge cannot read it. Now: the second edge's proxy asks
the home's auth over the link. With the home standby (station H2): sessions
move into PostgreSQL `control`, which then replicates. Mail is the same
case (`mail.db`, `nix/node-b.nix:1177`).

### 4.2 Without the load balancer (the overnight shape)

choir.news resolves to Node B. Node B is the only edge. Computers on Node A
are reached through Node B's proxy and the tunnel. This works for placement
and moves, and it is the first thing built. Every edge restart on Node B
still touches every request. Two edges behind the load balancer are later
(section 9.2).

## 5. Trust

A site's root reads every realization on it in the clear: `data.img` is not
encrypted at rest, and memory snapshots sit in plain files because the
encrypted snapshot volume is written but not enabled
(`internal/vmmanager/snapshot_vault.go:3-51`, `nix/snapshot-vault.nix`, not
imported by `nix/node-b.nix:650`). Only private tape artifacts are sealed
with the computer's key. So placing a computer on a site discloses it to
that site's root, and that cannot be taken back.

| Site class | Root is held by | May carry |
| --- | --- | --- |
| `platform-server` (Node A, Node B, later servers) | the platform's operators | every platform and user computer, and services |
| `owner-workstation` (the owner's Mac) | the owner | the owner's own computers and the drill computer |
| `person-workstation` (later) | that person | that person's computers |
| `org-server` (later) | the organization | the organization's computers, under its rules (fabric, section 1.2) |

**Enforcement**, each check independent of the others:

1. The placer refuses a placement whose site class does not admit the
   computer's owner.
2. The site's own admission refuses it again, from the signed placement.
3. Key escrow releases the computer's key only to an admitted site at the
   current epoch (section 2.2).
4. The gateway mints no model token for it elsewhere.

Placing a person's computer anywhere but a `platform-server` is that
person's act on their tape.

## 6. Failure modes

| Failure | Detected by | Effect | Recovery |
| --- | --- | --- | --- |
| A site dies | missed heartbeats at the home | its computers are unavailable; the proxy answers 503 with a page | the owner declares it lost; cold-recover on another site; work open at the loss closes as interrupted |
| Network partition between the sites | missed heartbeats both ways | the far site's computers cannot append, call models or be reached; they stall, they do not diverge | none automatic; when the link returns, heartbeats resume; if the owner declared the site lost meanwhile, the old realizations are fenced and stopped |
| A computer half-moved | the placement row is `moving` | before the epoch swap: S still owns it; after: T owns it | the placer finishes or abandons the move from the row; a crash before the swap leaves S's copy authoritative; a crash after is a markerless boot on T |
| A stale route | the far proxy's check that the computer is placed on it | a request reaches a site that no longer runs the computer | the far proxy refuses with a redirect hint; the near proxy asks the home again |
| A double start | the second boot's epoch at the head compare-and-swap, escrow and the gateway | the second realization cannot append, unseal or call a model | the site that is not placed stops it at its next heartbeat |
| Clock skew | heartbeat timestamps compared with the home's clock | wrong "unreachable" or a stale marker's 15-minute window misread | the epoch, not time, decides who may write; the marker's age is judged on the site that wrote it; heartbeats count beats, not wall time |
| A site's disk full | the site's admission and the 60 GiB deploy floor | starts, moves in and deploys are refused | the placer chooses another site; moves out are allowed and free space |
| The home unreachable | every site's relay | no appends, no model calls, no sign-in at the second edge | none automatic until a third vote exists (D3); planned switchover to the standby (H2) |
| The load balancer sends traffic to a drained edge | the edge's health endpoint already says down | new connections refused for one probe interval | clients retry; probe interval read before E2 |

## 7. The build order

### 7.1 Overnight: Node A takes the computers, one at a time

The owner's scope (2026-12-02): the drill computer there and back, then "Move
them all one by one", the owner's primary account last. Read (the lead's):
every owner computer except the paper moves tonight after the drill passes;
the paper moves only after the owner has seen the others in the morning.
Cold move first, warm move next.

Each station is one landing a Sonnet builder takes alone, in its own lane
(`lane new <name> --base origin/main`), with the failure list written as tests
before the code (CLAUDE.md, Proof). Red stations get two review seats.
Switches of Node A's system are the lead's to make and report; none between
02:30 and 03:00 UTC (production's backup).

| # | Station | Class | After | Beside (no shared files) |
| --- | --- | --- | --- | --- |
| N0 | Node A's kernel and Firecracker equal Node B's | red (host) | nothing | P1, Z1 to Z3 |
| N1 | Node A is a site | red (host, vmctl config) | N0 | P1 |
| N2 | The home seam: tunnel and relay | red (gateway and corpusd reach) | N1 | P1, P2 |
| P1 | Sites and placements | red (vmctl) | nothing | N0, N1, N2 |
| P2 | The epoch fence | red (tape, escrow, gateway) | P1 | N2 |
| P3 | The proxy routes to the placed site | red (routing) | P1, N2 | P2 |
| M5 | The cold move | red (vmctl) | P2, P3 | nothing |
| W1 | The warm move | red (vmctl, vmmanager) | M5 | nothing |

Fit: N0 to P3 are each a few hours with review and a deploy (about 13
minutes from push to serving at the median, `docs/big-picture.md`). M5 and
the moves fit tonight only if no review blocks twice; W1 may spill into the
morning. The facts that only the load balancer section needs (its probe
interval, the PROXY protocol setting) are read before E2.

File conflicts: P1, M5 and W1 all touch `internal/vmctl/`, so they are serial.
P2 touches `internal/platform/` and the gateway, not vmctl's placement code
beyond reading the epoch. P3 touches `internal/proxy/` only. N0 to N2 live in
the private repository `choir-hip/node-a-config` (branch `match-reality`
holds three ready commits), plus `nix/choir-site.nix` here for N1.

#### Brief N0: equal kernel and Firecracker on Node A

Read: `internal/vmmanager/snapshot.go:88-136` (what a resume compares),
the lead's measurement (Node A kernel 6.18.37, Node B 6.18.57; Firecracker
v1.17.0 on Node B). Change: pin Node A's kernel package and Firecracker to
Node B's exact versions in `choir-hip/node-a-config`; reboot Node A (allowed,
owner 2026-12-02). Tests first: a nix eval that fails when the two hosts'
kernel or Firecracker store paths differ. Proof on the host: `uname -r` and
`firecracker --version` equal on both; Node A boots. Rollback: boot the
previous generation. Must not touch: Node B; this repository's
`nix/node-b.nix`. Beside: P1, Z1 to Z3.

#### Brief N1: Node A is a site

Read: `nix/node-b.nix` (the vmctl, Firecracker, jailer and VM slice units,
about lines 1560-1990), `cmd/vmctl/main.go`, `internal/vmctl/ownership.go:1726-1830`.
Change: factor those units into `nix/choir-site.nix`, imported by
`nix/node-b.nix` with Node B's evaluated closure byte-identical, and by Node
A's config. On Node A, vmctl runs in site mode: it keeps local process state
only and boots nothing that the home has not placed on it (P1 supplies the
read; until then it boots nothing). Node A generates a host key on first boot;
its public half goes to the lead. Tests first: Node B's closure hash unchanged;
site-mode vmctl with no placements starts no VM; it reattaches nothing it does
not own. Proof on the host: Node A's generation names both commits; vmctl
answers health and runs no VM. Rollback: previous generation on Node A;
revert here. Must not touch: guest images, the deploy script. Beside: P1.

#### Brief N2: the home seam (tunnel and relay)

Read: `internal/vmmanager/manager.go:2136-2187` (kernel arguments naming
`http://<tap host address>:8082/8083/8084/8086/8087`), `internal/vmmanager/hostfirewall.go:171-205,578-594`.
Change: a WireGuard tunnel between the hosts (keys in each host's secrets,
never here). A relay, `choir-home-relay`, listens on each tap's host address
at those five ports and forwards to the home: on Node A over the tunnel, with
the site's signature; the home accepts relayed calls only from the tunnel
with a valid signature. The kernel arguments and the guest image do not
change. Tests first: a guest on Node A reaches only those five services;
nothing off the tunnel reaches them; an unsigned relayed call is refused.
Proof on the hosts: a probe VM on Node A reads corpusd's and the gateway's
health through the relay. Rollback: stop the tunnel and relay. Must not
touch: Node B's own guests' path (they keep direct calls tonight; section 1).
Beside: P1, P2.

#### Brief P1: sites and placements

Read: section 2 of this document; `internal/routeledger/sql_ledger.go`
(a control table with compare-and-swap, the pattern to copy);
`internal/vmctl/ownership.go:92-214,1726-1830`; `cmd/vmctl/main.go:235-303`.
Change: `sites` and `placements` in `control`, migrated by vmctl; `node-b`
row with roles home, site, edge; every computer placed on `node-b` at epoch 1.
Only the home's vmctl writes; every write is a compare-and-swap on `epoch`.
Every boot, wake and refresh path checks the placement names this host and
epoch. Routes `GET /internal/vmctl/placements`, `POST /internal/vmctl/sites/{id}/state`
(host callers only, as other control routes). A site-mode read for N1.
Tests first: an unplaced computer does not boot; two writers at one epoch,
one fails; a deploy or vmctl restart changes no placement; every existing
vmctl test passes unchanged. Proof on staging: after a deploy and a vmctl
restart, every computer is listed on `node-b`, epochs unchanged. Rollback:
revert; the tables are ignored. Must not touch: the proxy, corpusd, the
ring walk's selection. Beside: N0, N1, N2.

#### Brief P2: the epoch fence

Read: section 2.2; `internal/computerevent/appender.go`;
`internal/platform/computer_events.go` (the head compare-and-swap);
`internal/platform/key_escrow_http.go`; the token issue path at
`internal/vmmanager/manager.go:861-876,1147` and the gateway's token check.
Change: the realization gets `choir.placement_epoch` and `choir.site` as
kernel arguments. corpusd refuses an append whose epoch is not the current
placement's and records epoch and site in the receipt. Escrow releases a key
only to the placed site and epoch. The gateway refuses a token minted for a
stale epoch. Tests first: each of the three refuses a stale epoch and accepts
the current one; a receipt without epoch and site fails a test. Proof on
staging, drill computer only: bump its epoch by hand while it runs; its next
append, key request and model call are refused; restore and see it recover
through a planned restart. Rollback: revert; extra receipt fields stay
harmless. Must not touch: the paper; placement writes (P1 owns them).
**As built (review round 1):** the epoch is not a kernel argument the guest
reports: a credential is bound server-side to the epoch the controller
admitted (`placement.CheckAdmission`), the tape head and the key release read
the placement `FOR SHARE` in their own transaction, and the gateway holds
each epoch in memory, loaded at start and pushed by the mover
(`vmctl.BumpEpochFenced`, `FenceAndAwaitAck`). Beside: N2, P3.

#### Brief P3: the proxy routes to the placed site

Read: section 4.1; `internal/proxy/handlers.go:270-303,1193-1356`.
Change: the proxy asks the home's vmctl for the placement. Local: as today.
Node A: forward over the tunnel to Node A's proxy endpoint with the identity
headers it alone sets and the home's signature; Node A's side refuses a
computer not placed on it. `moving`: hold up to 60 s, then forward. An
unreachable site: 503 with a plain page. WebSockets relayed the same way.
Tests first: a request never reaches an unplaced site; client identity
headers are stripped; a hold during `moving` ends in the new site's answer,
not 502; local routing is unchanged. Proof on staging: Node B's computers
answer as before. Rollback: revert. Must not touch: vmctl, auth. Beside: P2.

#### Brief M5: the cold move

Read: section 3; `internal/vmctl/cold_recover.go`;
`internal/vmctl/deploy_refresh.go:23-122`; `scripts/off-host-backup.sh:279-299`
(the reflink clone). Change: `POST /internal/vmctl/computers/{id}/move
{target_site}` and `choir computer move`. Steps 1 to 7 of section 3:
admission at the target, clone and stream while running, the marker through
the deploy-refresh call (409 means wait), stop, second clone and changed
4 MiB blocks, epoch swap, cold boot on the target, the continuity receipt
on the tape, the source's clone kept until the receipt passes. Tests first:
no epoch swap before the final blocks land; a busy non-protected computer is
not stopped; a crash at each step leaves one owner; the receipt has its five
parts. Proof: the drill computer to Node A, a turn, an append and a model call
through choir.news, and back; both receipts equal. Rollback: move back;
revert. Must not touch: the paper. Beside: nothing.

#### Brief W1: the warm move

Read: section 3.1; `internal/vmmanager/snapshot.go:48-136,185-252`;
`internal/vmmanager/manager.go:673-742`; `internal/vmctl/host_stop_hibernate.go`.
Change: the move gains a warm form. Pre-copy the disk while running; pause;
snapshot memory; copy memory and the disk delta; restore on the target in the
same tap subnet and address; swap the epoch; resume. Relax two checks into
ones that can hold on another host: disk identity by a generation id written
in `meta.json` and in the image, not inode and device; the tap subnet
reserved at the target before the copy starts. Host kernel, Firecracker
version and CPU stay strict, and a failed check falls back to the cold move.
Tests first: a resume with a different generation id refuses; a target
without the subnet refuses before the pause; a mismatch falls back cold.
**Credentials on resume (epoch fence, station P2):** a snapshot holds the old
epoch's tape capability, privacy-key proof and gateway bearer in memory and on
its disk, and they are fenced the moment the epoch swaps (every refusal reads
"credential epoch behind placement; re-issue required"). The warm move must
therefore re-issue them at the admitted epoch on resume: vmctl's admit at the
target (`admissionFor`), then a fresh envelope and a fresh gateway bearer (an
ensure of the old bearer never raises its epoch), handed to the resumed guest
through the credential disk or the resume hook. Until it does, a resumed guest
at a higher epoch is refused and cannot recover without a cold boot. The
epoch itself is swapped through `vmctl.BumpEpochFenced`, which refuses unless
every home service reports its fence active.
Proof: the drill computer warm-moved and back, pause measured. Rollback:
revert; the cold move remains. Beside: nothing.

#### The per-move checklist (for every move tonight)

1. Not between 02:30 and 03:00 UTC. Not the paper.
2. Node A's free memory and disk exceed the computer's size with the floors.
3. Record the before half of the continuity receipt.
4. Move. Watch the proxy hold, not fail, during the pause.
5. On Node A: a page loads, the home's head advances with the new epoch and
   site in its receipt, a model call answers, no obligation closed as
   interrupted.
6. Record the after half; both halves equal.
7. Only then delete the source's clone, and start the next computer.

Order: the drill computer there and back; then each owner computer, smallest
first; the owner's primary account last; the paper after the owner has
looked, in the morning.

**Back-out:** move the computer back with the same route; the source's
clone is still there until step 7. If Node A is lost mid-night, the owner
declares it lost and every computer on it is rebuilt on Node B by
cold-recover (section 2.4).

### 7.2 In parallel overnight: fewer interruptions on one host

| # | Station | Class | Proves on staging | Rollback |
| --- | --- | --- | --- | --- |
| Z1 | The deploy restarts only services whose binary or unit changed | orange | a deploy that changes one service restarts one | revert |
| Z2 | The proxy closes streams at shutdown with a reconnect hint and hands its socket to the new process; Caddy retries an upstream for a short window | red (deploy routing) | 0 failed probes through a host deploy, with a WebSocket open | revert |
| Z3 | The gateway: old and new run side by side; the new takes calls while the old drains | red (gateway) | 0 refused model calls through a deploy | revert |

### 7.3 Later, in this order

| # | Station | Class | Owner's act |
| --- | --- | --- | --- |
| S1 | The service kind with placement and persistence (the revised I5); the probe on Node A | red | none |
| K1 | Mike's workstations kept as they are (owner, 2026-12-02); their migration later, with the manifest proof | red | none |
| Z4 | The proxy holds requests for a computer in planned refresh | red | none |
| E1 | Node A as a second edge (Caddy, proxy, session checks against the home's auth, the home's certificate) | red | none |
| E2 | The load balancer: both edges active, PROXY protocol, probes; drilled without DNS | red | **yes**: the load balancer's config |
| E3 | choir.news resolves to the load balancer | red | **yes**: DNS (D2) |
| H1 | Sessions and mail into PostgreSQL | red | none |
| H0 | Node B's own guests reach the home through the relay (section 1.1) | red | none |
| H2 | The home standby on Node A and a switchover drill | red | none (D6 answered) |
| R1 | The deploy runs the two-host sequence of section 9.1 | red | none |
| A1 | The Mac as a site (section 9.3) | red | **yes**: enrolment by passkey; D4 |
| F1 | A third vote and automatic failover | red | **yes**: D3, and money for a third server |

These are days of work, not weeks, and do not fit the overnight window.
Spending, irreversible deletion, DNS and the load balancer are the owner's
acts wherever they appear.

## 8. Decisions for the owner

**D1. Is Node A a site of the one cloud, or an independent second cloud?**
Why: the infrastructure mission read the ruling of 2026-12-01 as "an
independent host now" (`choir-infrastructure-after-exact-2026-11-28.md`,
N5). An independent cloud has its own accounts, tape and choir.news, and a
computer cannot move between clouds. Options: a site whose home is Node B;
an independent cloud; a site now and a second home later. **Default: a site
whose home is Node B.** Station I7 of that mission is read as this.
**Answered 2026-12-02:** "Site now, independent later" (section 1.1).

**D2. When does choir.news move onto the load balancer?** Why: it is the
only path to two edges, and it changes DNS and the load balancer, which are
the owner's. Options: after E2's drill without DNS; now; never (one edge,
moves only). **Default: no change until E2's drill passes; then the owner
is asked once with its result.**

**D3. Automatic failover, and its third vote.** Why: without a third vote, a
dead host is downtime until the owner declares it lost; with one, the home
fails over without the owner. Options: no automatic failover; the Mac as a
witness that holds no data; a third server (money). **Default: none; a
host's loss is declared by the owner from the phone or the command.**

**D4. What may run on the Mac that holds the key to main?** Why: a guest
that escapes on the Mac reaches that key. Options: only the owner's own
computers and the drill computer; also services that run lane code; the key
moved to a hardware key first. **Default: only the owner's computers and the
drill computer, and A1 starts after the server sites.** **Answered
2026-12-02:** "Design for it, build after".

**D5. Mike's three workstations after the move.** Why: the owner asked for
them kept and migrated with continuity; they are Cloud Hypervisor guests
whose vault identifies callers by Cloud Hypervisor's socket, and the service
kind launches Firecracker. Options: kept as units of Node A's own config,
booted from their existing disks, until Mike is a service tenant; converted
into service VMs now; moved into the Mac. **Default: kept as units of Node
A's config, unchanged.** **Answered 2026-12-02:** keep them as they are.

**D6. Room on Node A for the home standby.** Why: Node A's disk is 84% used,
364 GiB of it Mike's per-turn workstation snapshots (undo history, not
copied to the drive), and the standby needs about 200 GiB. Deleting them
cannot be undone. Options: delete them; copy them somewhere first; rent
storage; delay H2. **Answered 2026-12-02:** the owner approved deleting
the snapshots; the lead deleted them (94 subvolumes). Space no longer holds
H2 back. H2 still waits for the work before it.

**D7. Memory carried on moves.** **Answered 2026-12-02:** "Cold move first,
warm move next". The warm move (section 3.1, station W1) follows the cold
move tonight.

## 9. Later: designed for, not built overnight

Each part below is written so the overnight stations do not have to be undone. None is a full design.

### 9.1 Deploys with no downtime

#### What a deploy restarts today

| Piece | What happens now | Gap seen | Source |
| --- | --- | --- | --- |
| auth, maild, corpusd, proxy | restarted together on every host deploy, changed or not | 5 failed requests over 10 s once (proxy stop); none in 417 probes on another deploy | `node-b-ci-deploy:474-479`; L1 report, lines 95-129 |
| gateway | drains, then restarts | model calls refused 2 min 39 s, up to 11 min | `nix/node-b.nix:2740,2818`; L1 report |
| Caddy | reload, or restart if reload fails | a restart drops open connections | `node-b-ci-deploy:480-484`; `nix/node-b.nix:969-970` |
| vmctl | restarted; VMs keep running | none for computers; 180 s health wait | `nix/node-b.nix:1637-1640`; `node-b-ci-deploy:546-576` |
| PostgreSQL | not restarted by the deploy | none | `node-b-ci-deploy` (no restart found) |
| each active computer | planned refresh, one at a time | about 12 s for one computer; the paper's boot about 38 s plus readiness, with stalls of 1 min 45 s seen | `docs/evidence/density-d2-snapshot-survives-deploy-2026-10-26.md:26-28`; `docs/reports/lu-guest-updates-design-2026-10-14.md:782`; `docs/problems/boot-reads-with-the-seed-shape-2026-10-23.md:19` |
| hibernated computers | nothing; they wake on the new release or cold-boot when the checks refuse | a cold boot is about 10 s | `guest_release.go:410-421`; `docs/problems/start-refused-for-memory-no-reclaim-2026-10-26.md:125` |
| a NixOS change that needs a reboot | the deploy has no reboot path | the whole host | not built |

The proxy holds no request through any of this. On a lost upstream it
answers 502 (`internal/proxy/handlers.go:298-300`).

#### On one host, before any second host

These are stations Z1 to Z4 (section 7).

1. Restart only the services whose binary or unit changed.
2. The proxy closes streams at the start of shutdown with a reconnect hint,
   and the new proxy accepts before the old stops (a socket handed over by
   systemd).
3. Caddy retries an upstream that refuses for a short window
   (`lb_try_duration`), so a restart is a pause, not an error.
4. Two gateway instances, old and new: the new takes calls while the old
   drains. Model calls stop being refused during a deploy.
5. The proxy holds requests for a computer in a planned refresh and forwards
   when it is ready.

After these, a host deploy that does not reboot the host fails no request.
Each refreshed computer still pauses for its restart.

#### With two server hosts

The sequence for a deploy that changes the host itself:

1. Deploy to the site that is not the home (Node A) first. Drain its edge at
   the load balancer. Move its computers to Node B by planned moves. Switch
   and, if needed, reboot. Bring it back and undrain the edge.
2. For Node B: drain its edge. Move its computers to Node A. If the home
   itself must restart (PostgreSQL, corpusd, the stores), switch the home to
   the standby on Node A (station H2): stop writes, let the replica catch up,
   promote it, point the relays at it. Then switch and reboot Node B.
3. Move computers back only when a measured reason (capacity, locality)
   says so; a move is not free.

**What is still interrupted, honestly:**

- **Each computer pauses once per refresh or move**: stop, the final block
  copy, a cold boot and the marker resume. About 10 to 40 s for most; the
  paper longer (its boot plus readiness). Held at the proxy, so a request
  waits instead of failing.
- **A computer mid-turn** waits: the refresh answers 409 and is retried. A
  protected computer is restarted busy: its turn resumes once from the
  marker, and the model call in flight is made again.
- **Open WebSockets and streams** reconnect once per edge drain.
- **A home switchover** refuses writes for its duration, which is measured
  in station H2; PostgreSQL's own promote is seconds.

#### Is it possible with two nodes?

Yes, for planned deploys, under two conditions: the load fits on one host
while the other is drained, and the home's state is replicated to the other
host. No, for unplanned loss: two hosts cannot fail over automatically
without risking two writers, so a dead host is downtime until the owner
declares it lost. A third machine changes two things: capacity to drain one
host while the other two carry the load (needed once the load outgrows one
host), and a third vote, so the home can fail over without the owner.

**What the Mac changes:** little for downtime. It can be the third vote (a
witness that holds no data) if the owner chooses (D3). It is not capacity
for other people's computers (section 5).

### 9.2 The edge with the load balancer

The OVH load balancer's 443 farm passes TCP through. So:

- **It gives:** two edges behind one address; health probes that take an
  edge out; no TLS keys on the load balancer.
- **It does not give:** HTTP-level retry (it cannot replay a request that
  failed on one edge); stickiness by session (not needed, because any edge
  serves any computer); the client's address (Caddy sees the load
  balancer's, unless the farm sends the PROXY protocol header and Caddy is
  set to read it; client addresses matter for sign-up bounds and logs).
- **TLS** ends in Caddy on each edge. Caddy runs its default automatic HTTPS
  today, with no `tls` or `acme` setting (`nix/node-b.nix:839-918`). Behind
  passthrough, an ACME challenge can land on the wrong edge, so renewal
  would fail at random. The design: the home's Caddy alone obtains the
  certificate by HTTP-01; the other edges forward
  `/.well-known/acme-challenge/` on port 80 to the home and load the
  certificate the home hands them over the tunnel. This needs a port 80
  farm on the load balancer, or the home's port 80 reachable as today.
- **WebSockets and streams** are TCP connections pinned to one edge for
  their life. A drained edge closes them with a reconnect hint; clients
  reconnect to the other edge in about a second. Today nothing closes
  streams early: Go's `Shutdown` waits up to 10 s
  (`internal/server/server.go:304-363`) and drops hijacked WebSockets when
  the process exits. The front end's session check retries 5xx three times
  over about 7 s (`frontend/src/lib/auth.js:655-693`); other clients' retry
  behaviour was not read.
- **Draining an edge** means its health endpoint answers "down" first, the
  load balancer stops sending new connections after its probe interval
  (not read; read before E2), open streams are closed with a hint, and
  only then is anything restarted.

Moving choir.news onto the load balancer is a DNS change: the owner's act
(decision D2). It is tested first without DNS, by sending requests for
choir.news to the load balancer's address directly.

### 9.3 Hosts of different kinds

#### The host contract

The placer speaks to every site through one contract, so it does not care
what runs the guest:

| Call | Meaning |
| --- | --- |
| `Heartbeat(site_record)` | capacity, free now, the placements it runs, their epochs |
| `Realize(id, epoch, release, arch, disk_source, mem, vcpu, network_policy)` | boot cold; `disk_source` is local, a stream from another site, or cold-recover from the home |
| `Stop(id, planned \| kill)` | planned asks the guest for its marker first |
| `Hibernate(id)` | a memory snapshot if the backend can; otherwise a planned stop |
| `CloneDisk(id) -> stream`, `ApplyBlocks(id, stream)` | the move's two copies |
| `Relay` | the guest's host-service ports, forwarded to the home |

On Node B the contract is today's vmctl calling vmmanager. Underneath, the
`vmbackend` seam (Backend, Caps, PlanLaunch) has Firecracker and Cloud
Hypervisor backends and a conformance suite on an unmerged branch
(`origin/recovered/vmbackend-2026-10-14`, b6f27ded4; nothing imports it).
Using it is the way to add a backend without touching vmctl.

#### Linux servers

Firecracker under the jailer, as Node B. Node A gets the same NixOS site
module from the private repository. Same architecture, so the same images.

#### macOS (Apple silicon)

The real options, from `docs/reports/desktop-sync-and-local-vms-2026-10-14.md`
(section 3 and the table at lines 434-437):

| Option | Runs on | Constraint |
| --- | --- | --- |
| **vfkit**, a command-line VMM over Apple's Virtualization framework, one process per guest | every Apple silicon Mac | no memory snapshot through vfkit (unconfirmed for current versions), so hibernate is a stop |
| Apple's framework in-process (`Code-Hex/vz`) | same; save and restore need macOS 14 | in the app's process, every computer dies with the app; so only as a small helper process per guest |
| a Linux VM with Firecracker nested inside | M3 or later with macOS 15 | not this Mac (M1) |
| libkrun / krunkit | macOS 14 on arm64 | no snapshots; a second VMM to reason about |

The fabric chose vfkit as a `vmbackend` backend with `Caps{Snapshot:false}`,
one subprocess per guest, never in the app's window process (fabric, section
8.2). This design keeps that. The aarch64 guest boots on the Virtualization
framework: gVisor was measured inside it on 2026-11-04
(`docs/evidence/gvisor-arm64-mac-guest-2026-11-04.md`). No page in
`docs/reference` covers Mac virtualization; one is written when the backend
is built.

What the Mac lacks that the servers have: no per-guest tap with a fixed
address (Apple's NAT gives none), so a guest's identity to host services
must come from vsock or a per-boot token, not its address. The vsock design
exists (`docs/design/vsock-control-plane-and-nic-removal-2026-10-22.md`);
only fields are in the code (`internal/vmmanager/manager.go:137-138,361-362`),
so it is not built.

#### Windows and desktop Linux

Desktop Linux is a server site with a different availability: Firecracker
on KVM, the same contract. Windows: Firecracker inside WSL2, which offers
nested KVM, or Hyper-V directly as its own backend. Neither is designed
further here.

#### What a workstation host may and may not carry

| It | So |
| --- | --- |
| sleeps, reboots for updates, moves networks (the iMac "never sleeps", owner, 2026-12-01; a laptop would) | sleep pauses the VM and is not a restart; an update is a planned stop with the marker; it carries nothing the platform needs to be always on: not the paper, not a `public_platform` or `critical_protected` computer, not a service |
| is behind NAT | it dials out; the home never dials it; its computers are reachable only while its session is up, and the proxy says so otherwise |
| holds the key that can write to main | it carries only the owner's own computers and the drill computer; never a service VM that runs lane code, and never another person's computer (decision D4) |
| has 16 GB and is also the build Mac | admission reserves the lead's builds and simulators first; one computer of 4 to 6 GiB at a time |
| has a slower uplink than the servers | the paper and any store over a few GiB move to it only by an owner act that shows the copy time first |

### 9.4 The service kind and user apps

The revised [service kind](service-vm-kind-2026-11-28.md) is a platform VM
with no tape and no owner session. For more than one host it gains:

- **a placement**, in the same `placements` table, keyed by the service's
  name; its catalog entry states where it may run (`site: node-a`, or a
  class);
- **a persistence class** per disk: `cache` (not backed up, may be dropped)
  or `kept` (backed up, moved with the continuity manifest of section 3);
- **moves by the same steps** as a computer's, with no marker: a service
  resumes nothing, and its tenant closes its own interrupted work;
- **the lander is no longer a tenant**: landings verify on GitHub Actions
  (CLAUDE.md, Review; `docs/changes/2026-12-01-land-verify-on-actions.md`).
  The tenants are the builder, then Mike.

**User apps later** attach as a second value of the record's `principal`,
`computer:<ComputerID>`. That one value brings with it: placement checked
against that computer's owner's trust (section 5), secrets from the
per-computer vault, network reach granted by the owner's act on the
computer's tape, and cost charged to that computer's owner. The record, the
launch path, the moves and the accounting do not change.

**Mike.** Short term, a service: its backend and its three workstations on
Node A. Long term, an app agent inside a person's Choir computer, with its
front end embedded in choir.news and popping out to a full-screen web app
(owner, 2026-12-01). Nothing in the service form needs to survive that.

## 10. Deliberately not designed yet

- Writer checkout (fabric mode L), offline work on the Mac, branches of a
  computer's tape, and their failure modes (fabric, sections 2.3 to 2.6).
- The Windows and desktop Linux backends beyond a sentence.
- Live migration with memory.
- More than one home (sharding a cloud), and private clouds of their own.
- The tool for PostgreSQL replication and failover.
- Payment for user apps and for running on one's own desktop.
- Sites in more than one data centre.
- The vaults' own designs; this design names only where they release keys.

## The route to Node A as home (2026-12-06)

The owner ruled on 2026-12-06 that Node A becomes home, that Node B stays a
live second host holding a copy of the critical data and not of computers'
images, and that the offsite copy is the owner's external disk
([mission](../definitions/choir-multi-host-2026-12-06.md), owner_rulings).
This section is the route; it replaces the order of stations H1, H0, H2 in
section 9 for the first switch.

**The route.** Build Node A as a standby of today's home (the database by
streaming replication, the files by copy), switch to it once by plan, then
turn the copies round so Node B is Node A's standby. The parts of the
standby are the parts the owner wants afterwards, so nothing is built
twice. A planned switch stops every writer first, so it loses nothing and
needs neither sessions in the database (H1) nor one address for home (H0).
Both still matter later: H1 for an unplanned loss, H0 once Node B runs
computers again.

**What fixes home to one machine today** (each is a station of the mission):

| What | Where | Station |
| --- | --- | --- |
| The home site's id is the constant `node-b` | `internal/placement/store.go`, used in the mover, the placement gate, the watcher, the site controller, the proxy | H3 |
| Home's services are declared only in Node B's file | `nix/node-b.nix` (moved to `nix/choir-home.nix` on 2026-12-06; Node B's file keeps the machine, and the module still names Node B in places, listed in [the change](../changes/2026-12-06-homes-services-are-a-shared-module.md)) | H4 |
| The role is fixed when the system is built | `nix/choir-site.nix` (`isHome`) | H5 |
| The tunnel module refused a home on nftables, Node A's firewall (written for both forms 2026-12-06, not yet run on a host) | `nix/choir-site-seam.nix` | H6 |
| The deploy job knows only Node B | `.github/scripts/node-b-ci-deploy`, the deploy job | R1, or a deploy freeze over the switch |

**Order.** The paper moves to Node A first: a site's controller adopts only
the computers it started on home's instruction, so a paper still running on
Node B when Node B became a site would be stranded. After that every
computer is on Node A and the switch changes only where home's services
run.

**The copies.**

| Store | Size | Copy | Critical |
| --- | --- | --- | --- |
| The databases (`control`, `graph`) | 51 GiB | base backup, then asynchronous streaming over the tunnel | yes |
| Tape segments | 137 GiB | file copy on a loop (append-only until sealed, rewritten once by compaction) | yes |
| The content stores and capture bodies | 106 GiB | file copy of new files (immutable) | yes |
| The keys inside the artifact tree | small | with the artifact copy | yes, the most |
| Sign-in, mail, the registry of computers, gateway files | under 1 GiB | an online copy every five minutes | yes |
| Computers' images | 107 GiB and growing | not copied; the drives' mirror, by the owner's ruling | no |

The database stays asynchronous: with two machines, a synchronous standby
that dies stops every commit on home.

**What an unplanned loss can lose.** A tape append is written and synced
into a segment file, and acknowledged by a database commit that names it.
The file copy is always some seconds behind that commit, and the sign-in
and mail files up to five minutes. Until the tape's writer replicates each
append before it answers, or a promotion checks every head against the
records it names, an unplanned loss of home can drop the last seconds of
appends. A planned switch cannot.

**Secrets.** The signing keys, the escrow keys, the owner-act, instruction
and forward keys, the database password and the provider credentials go
host to host once, never through a repository, CI or a chat, and before
Node A's system first includes home's module: that module makes any key it
does not find, and a freshly made instruction key would not match the one
in use. Tunnel keys and each host's own tokens are never copied.

**Read off the hosts, 2026-12-06.** Node A already serves ports 80 and 443
(the other project's web server), so Choir's public names are added to that
server's configuration or it gets a second address. The other project's
workstations run under a different hypervisor than Choir's computers, so
home's reaper of unowned Choir VM processes does not see them. Node A has
18 of 31 GiB of memory free with five computers running; home's services
and the paper take about 10 GiB on Node B.

**Refused.** Synchronous replication between the two; any automatic
promotion; both hosts in the home role at once; a deleting file copy from a
source that may be unmounted; a switch while the paper is on Node B, during
a deploy or during a move; deleting anything on Node B, or Node B's backup
repository on Node A, before the reverse copy is proved.

**Service VMs.** The builder, the lander and transcription as VMs the
platform places need the service-VM kind
([design](service-vm-kind-2026-11-28.md)), of which nothing is built. They
follow the switch; until then Node B can serve as Node A's remote builder,
the mirror of today's arrangement.

## The standby, and why the switch is not designed yet (2026-12-06)

A first design of station H2 (a standby on Node A and a drill that switched
home there and back in one window) went to both review seats before any
build. Both said change first. What they found decides the shape, so the
result is recorded here in place of that draft.

**What the review settled.**

1. The return cannot run as designed. `adopt-home` refuses while the old
   home holds computers; after a forward switch Node A holds all six. A
   return needs either that guard changed for a home that keeps its
   computers, or the computers moved first. So "there and back in one
   window" is not a drill of today's code.
2. Stopping home's services by name is not a fence. Timers, sockets, a
   unit that requires the database, or a reboot bring a writer or the old
   primary back. The host that stops being home needs a built form that
   says so, which is the problem already recorded for the site form.
3. Promotion is the point of no return, not the step after it, and the
   order was wrong: the primary is stopped first, its final position read
   from the stopped cluster, and the standby must have received at least
   that before it is promoted. Every check that can refuse comes before.
4. Forwarding the public address from Node B to Node A over the tunnel
   breaks what the services trust: a loopback peer is host-internal, and
   the two refused prefixes are refused by the edge. The hop needs its own
   credential and its own refusals.
5. More state lives outside the database and the file store than the
   draft copied: sign-in and session files, the mail queue and its keys,
   the registry of computers, the gateway's files. Each needs an inventory,
   a continuous copy, and a last pass with writers stopped.
6. A pull that never deletes leaves repacked tape segments beside their
   replacements; a reader of the copy would see records twice. The copy of
   the tape tree must delete, guarded so that an absent source cannot empty
   it.
7. A replication slot with no cap lets a stalled standby fill home's disk.
   The cap is set before the slot exists (the tunnel change already sets
   `max_slot_wal_keep_size`), and the slot's state is alerted on.

**What is built now: the standby, with no switch.** This is the part that
makes a loss of Node B survivable, and none of the findings above stand in
its way.

- The database streams to Node A through a capped, named slot; the base
  backup goes through the fence once, watched (the first load of those
  rules on a host).
- Every tree of home's state is copied to Node A on a timer by one unit
  that holds a lock: the inventory first (read from the units' state
  directories and the code, not from memory), then a pull as a user that
  can only read, with deletes for the tape tree behind a sentinel check,
  never in place, with owners mapped.
- Home's keys are copied once, host to host, and a check compares every
  file's content, owner and mode.
- Node A reads its lags (bytes of WAL behind and whether the slot is
  active; the age of the last complete pass of each tree) and alerts
  through the host alerts.
- The proof is a restore rehearsal on Node A that touches nothing live: a
  second PostgreSQL started from a snapshot of the standby's data on
  another port, promoted there, and home's services' own readers run
  against it and the copied trees (the tape's record count against home's,
  a sign-in file, a mail key). That is the count that says the copy is
  usable, without a switch.

**What waits for its own design round.** The planned switch needs, first:
the guard of `adopt-home` for a home that keeps its computers; a built
not-home form for Node B and the deploy that respects it (the recorded
problem); the credentialed edge hop or the address moved; the corrected
order above. Until then, losing Node B means a restore on Node A from the
standby by hand, with up to the lag lost, and that is already far better
than the restore from backups it replaces.

### The standby's copy, from an inventory of home's state (2026-12-06)

Measured on Node B and read in the code the same day. Everything is under
`/var/lib/go-choir` on one btrfs subvolume (`@`, which is also `/`).

| What | Size | How it is written | How it is copied |
| --- | --- | --- | --- |
| PostgreSQL, one cluster (`control`, `graph`), no unlogged tables, no archiving | 53 GiB, about 9 GB of WAL a day | | streaming replication through a capped slot |
| `platform-artifacts/tape-seg` | 137 GiB | append with fsync; sealed segments immutable; repack and purge delete; `*.compact-*` temporaries | with delete, behind a sentinel |
| `platform-artifacts/sha256/{file-cas-chunks,file-cas-roots,og,platform-update}` and the legacy loose tape files | 49 GiB | immutable, temp then rename (`*.tmp-*`); a collector deletes | with delete, behind a sentinel |
| `platform-artifacts/capture-bodies` and the other immutable trees (flat text files, sweep archive, computer inputs, checkpoints, the collector's log) | 55 GiB | immutable, temp then rename (`.body-*`) | no delete |
| `platform-artifacts/capture-fts` | 1.4 GiB | SQLite rewritten in place | not copied: corpusd rebuilds it |
| `auth/auth.db`, `mail/mail.db`, `mail/users/*/mail.db`, the account-deletion ledger | 30 MiB | SQLite in WAL mode | from the snapshot, database with its WAL; the ledger after the database |
| mail attachments; the gateway's receipts, identities and two spend files; front-importance scores and call records; the registry of computers (`vm-state/ownerships.json`), move receipts, the destructive-act log, the stop floors and recovery conditions | 1.1 GiB | append, or temp then rename | plain copy, temporaries excluded |
| keys and credentials: `secrets/` (26 files), `auth-signing/`, `unit-env/` and the env files beside it, the three key files inside `platform-artifacts` | kilobytes | written once; eleven are generated if missing | once, host to host, by hand; then a check of content, owner and mode at every pass. Never generated on the standby |

Not copied: the computers' images and jail, the tunnel key, the backup's
keys and cache, the machine id, the web server's certificate store, deploy
output, guest releases, caches and logs, and the legacy trees no unit
writes.

About 297 GiB in all; about 8 GB of files and 9 GB of WAL change a day.

**The copy, after a second review (same day).** A first form (a snapshot
of the whole root subvolume, pulled tree by tree with rsync, the database
streamed beside it and rewound to the files' position at a restore) went
to both seats and was sent back. A streaming standby cannot be rewound;
"the database no later than the files" is right for creates and wrong for
deletes; one mutable mirror has no last complete version; a snapshot of
the root pins and exposes far more than state; and owner, mode, link and
delete semantics over rsync each needed their own rule. One change of
frame answers all of them:

**Home's durable state lives in one btrfs subvolume, and the standby is
that subvolume's snapshots, shipped.**

- On Node B a subvolume `state` holds PostgreSQL's data directory and the
  state trees of the table (the file store, sign-in, mail, the gateway's
  files, front-importance, and a small directory the controller's five
  small files are mirrored into). The old paths are bind mounts of it.
  Images, the jail, releases, caches, logs, the tunnel key and `secrets/`
  stay outside.
- A read-only snapshot of `state` is one instant of everything: the
  database as after a power cut, which it recovers from by design, and
  exactly the files that existed at that instant. There is no pairing to
  compute and nothing to rewind.
- Each pass, Node A asks for a snapshot and receives it with
  `btrfs send` (incremental against the last one both hosts hold) into
  `btrfs receive`. The result on Node A is a read-only snapshot, complete
  or absent, with owners, modes, links, sparseness and deletions exactly
  as on home, and no walk over a million files. Node A keeps the last
  several (hourly for a day, daily for a week): a bad deploy or a dropped
  table on home does not destroy the copy.
- The database is not streamed in this build. The loss at an unplanned
  failure is the pass interval (fifteen minutes) plus the send; a planned
  switch later ends with one last send with writers stopped, which loses
  nothing. Streaming can be added for a smaller loss; the tunnel change
  already carries it.

**What protects home.**

- The send is one forced command for one key, admitted from Node A's
  tunnel address only, with no argument; the stream is read by root on
  Node A into a directory only root reads. A second forced command prints
  the list of snapshots. Nothing on Node A can name a path on home.
- Node B keeps one snapshot (the parent of the next send). It pins only
  what `state` rewrote since. A reaper on Node B drops it when free space
  nears the floor or it is a day old, whatever Node A is doing; the next
  pass is then a full send, and that is alerted.
- The stream is rate-limited below the uplink the public site needs, and
  the unit has a time limit and keepalives.
- Keys: `secrets/`, `auth-signing/` and the env files are copied once by
  hand, host to host, and a manifest of name, checksum, owner and mode
  (printed by a third forced command; no content) is compared every pass.
  A mismatch fails the pass.

**The one-time move on Node B** (red, a window of about fifteen minutes
with home down, on the owner's word): stop home's services and
PostgreSQL; create the subvolume; copy each tree into it by reflink (no
second copy of the data); compare names, sizes and counts; put the bind
mounts in place by the same deploy; start; the old directories are
removed only after a day. The way back is to remove the mounts and start
on the old directories, which nothing has touched.

**What proves the copy** (on Node A, touching nothing live, after each
day's last pass and on demand): a writable snapshot of the newest
received one; PostgreSQL started on it on another port in a network
namespace with no route out; it must recover and pass `pg_amcheck`; every
SQLite file must pass its integrity check; every tape segment and object
the rows name must be present with its recorded size; the count of
missing things is the result, and zero is the pass. Services are not
started in the rehearsal.

**Lag readings on Node A**, alerted when over forty-five minutes: the age
of the newest complete received snapshot; the key manifest's last result;
the rehearsal's last result and age.
