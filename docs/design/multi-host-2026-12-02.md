# Multi-host: more server hosts, the Mac as a host, and deploys with no downtime

Standing: undecided | kind: wanted | settled-by: nothing yet; one agent's reading of the code at origin/main 0e055819e and of the documents named below on 2026-12-02; not reviewed by a panel or read by the owner | note: section 8 holds the owner's decisions with the defaults the work proceeds on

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
changed three things: memory never moves; a disk moves by pre-copy then a
small final copy; the paper never goes to the Mac.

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
  partly stale since the cutover and re-checked in station M0). Every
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
| Memory snapshot | no | it is bound to host CPU, kernel, Firecracker version, disk identity and tap subnet (`snapshot.go:88-136`); the target cold-boots |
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
| The load balancer sends traffic to a drained edge | the edge's health endpoint already says down | new connections refused for one probe interval | clients retry; probe interval read in M0 |

## 7. The build order

### 7.1 Overnight: Node A takes a computer

Each station is one landing a Sonnet builder can take alone, in its own lane
(`lane new <name> --base origin/main`), with the failure list written as tests
before the code (CLAUDE.md, Proof). Every red station has two review seats and
a deployed proof on staging. The overnight set assumes the defaults of D1
(Node A is a site of the one cloud) and D5.

| # | Station | Class | Depends on |
| --- | --- | --- | --- |
| M0 | Facts | green | nothing |
| N1 | Node A is a site | red | M0; the private repository for Node A's config |
| N2 | The tunnel and the relay | red | N1 |
| P1 | Sites and placements | red | nothing (code on Node B only) |
| P2 | The epoch fence | red | P1 |
| P3 | The proxy routes to the placed site | red | P1, N2 |
| M5 | Node A takes a computer | red | P2, P3 |

P1 starts at once beside M0 and N1. N2 waits for N1; P2 for P1; P3 for P1 and
N2; M5 for all. Z1 to Z3 (section 7.2) run beside all of them.

**M0. Facts** (green; read-only on both hosts). Time a 10 GiB copy from Node
B to Node A and back. Read both CPUs' model strings, kernels and Firecracker
versions. Read the load balancer's farms, probe interval and PROXY protocol
setting from the OVH panel or API (the owner's credentials; read only). Read
Node A's free disk and memory now that Mike is stopped. Re-check the
portability inventory's blockers
(`docs/evidence/portability-inventory-and-verification-2026-10-28.md:30-86`)
against main. Output: a section in
`docs/evidence/infrastructure-start-facts-2026-11-28.md`. Rollback: none.

**N1. Node A is a site** (red; in the private repository, not this one).
Node A's NixOS config imports the site module: Firecracker, the jailer, the
VM slice, vmctl in **site mode** (it keeps only local process state; the
computer's record and its placement come from the home), the guest images for the current release, a host
key generated on first boot. Mike's units stay stopped (owner, 2026-12-01).
This repository gains only the module, `nix/choir-site.nix`, factored out of
`nix/node-b.nix` so both hosts import the same lines; Node B's evaluated
closure must not change. Fails if: Node B's closure changes; vmctl on Node A
starts a VM with no placement; Node A's generation does not name the commit.
Proof: Node A's generation names the commit; `vmctl` answers health; it runs
no VM. Rollback: boot the previous generation.

**N2. The tunnel and the relay** (red: it opens a path to corpusd and the
gateway). A WireGuard tunnel between Node A and Node B, keys in each host's
secrets and never in the repository. On Node A, a relay listens on the host
side of each tap at the ports the guest's kernel arguments name (`8082`,
`8083`, `8084`, `8086`, `8087`; `internal/vmmanager/manager.go:2149-2167`)
and forwards to the home over the tunnel, adding the site's signature. On
Node B, the host services accept relayed calls only from the tunnel's
address with a valid site signature. Fails if: a guest on Node A reaches
anything at the home but those five services; anything on the public
internet reaches them; a relayed call arrives without the site's signature.
Proof: a probe VM on Node A gets corpusd's and the gateway's health through
the relay and nothing else. Rollback: stop the tunnel.

**P1. Sites and placements** (red: vmctl). The two tables of section 2.1 in
`control`, created by vmctl's migration; one `sites` row for `node-b` with
roles home, site and edge; every existing computer placed on `node-b` at
epoch 1. The home's vmctl is the only writer; every write is a
compare-and-swap on `epoch`. vmctl on any host boots, wakes or refreshes a
computer only if its placement names this host at the epoch it holds.
Owner and operator routes: `POST /internal/vmctl/sites/{id}/state`,
`GET /internal/vmctl/placements`. Fails if: a computer with no placement row
boots; a vmctl restart or a deploy changes any placement; two writers both
succeed at one epoch; any existing behaviour on Node B changes. Proof on
staging: a deploy and a vmctl restart change nothing, and the table lists
every computer on `node-b`. Rollback: revert; the tables are ignored.

**P2. The epoch fence** (red: tape, escrow, gateway). The realization is
given its placement epoch and site at boot (a kernel argument beside the VM
id). corpusd's head compare-and-swap refuses an append whose epoch is not
the current placement's; the signed receipt records epoch and site. Key
escrow releases a computer's key only to the placed site at the current
epoch. The gateway refuses to mint a token for a realization at a stale
epoch. Fails if: any of the three accepts a stale epoch; an append on the
current epoch is refused; the receipt lacks epoch or site. Proof on
staging, on the drill computer only: bump its epoch by hand while it runs
and see its next append, its next key request and its next token refused;
put the epoch back and see it recover through a planned restart. Rollback:
revert; receipts written meanwhile keep their extra fields.

**P3. The proxy routes to the placed site** (red: routing). The proxy asks
the home's vmctl for the placement. Local: as today. On Node A: forward over
the tunnel to Node A's vmctl-reported guest address, with the identity
headers the proxy alone sets and the home's signature; Node A's side checks
the computer is placed on it and refuses with a hint otherwise. Moving: hold
up to 60 s. Unreachable site: 503 with a plain page. WebSockets are relayed
the same way. Fails if: a request reaches a site that does not hold the
placement; identity headers from a client survive; a WebSocket breaks when
the computer is not moving. Proof: section 4's routing for a computer on
Node B is unchanged on staging. Rollback: revert.

**M5. Node A takes a computer** (red: vmctl). The move of section 3, as an
operator route `POST /internal/vmctl/computers/{id}/move {target_site}` and a
`choir` command. It uses the existing deploy-refresh call for the marker,
the backup's reflink clone for the disk, and cold boot on the target. The
continuity receipt of section 3 is written to the tape as an event of the
move. Fails if: the epoch swaps before the final copy lands; a busy
non-protected computer is stopped; the receipt is missing any of its five
parts; the source deletes its clone before the target's proof. Proof: the
drill computer (never the paper or the owner's computers) moved to Node A,
used through choir.news (a turn, an append, a model call), moved back; both
receipts equal. Rollback: move it back; revert.

**After M5, "Node A is a second Choir host that can take a computer" is
true.** Owner's acts in this set: none, except reading the load balancer's
settings in M0 with the owner's credentials.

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
| W1 | Mike's workstations up on Node A under its new config, with the manifest proof | red | D5 |
| Z4 | The proxy holds requests for a computer in planned refresh | red | none |
| E1 | Node A as a second edge (Caddy, proxy, session checks against the home's auth, the home's certificate) | red | none |
| E2 | The load balancer: both edges active, PROXY protocol, probes; drilled without DNS | red | **yes**: the load balancer's config |
| E3 | choir.news resolves to the load balancer | red | **yes**: DNS (D2) |
| H1 | Sessions and mail into PostgreSQL | red | none |
| H2 | The home standby on Node A and a switchover drill | red | **yes** if disk must be freed (D6) |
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
drill computer, and A1 starts after the server sites.**

**D5. Mike's three workstations after the move.** Why: the owner asked for
them kept and migrated with continuity; they are Cloud Hypervisor guests
whose vault identifies callers by Cloud Hypervisor's socket, and the service
kind launches Firecracker. Options: kept as units of Node A's own config,
booted from their existing disks, until Mike is a service tenant; converted
into service VMs now; moved into the Mac. **Default: kept as units of Node
A's config, unchanged, with the manifest proof (W1).**

**D6. Room on Node A for the home standby.** Why: Node A's disk is 84% used,
364 GiB of it Mike's per-turn workstation snapshots (undo history, not
copied to the drive), and the standby needs about 200 GiB. Deleting them
cannot be undone. Options: delete them; copy them somewhere first; rent
storage; delay H2. **Default: nothing is deleted; H2 waits; everything
before it proceeds.**

**D7. Memory carried on moves between identical servers.** Why: carrying a
memory snapshot would make an idle computer's move a sub-second wake
instead of a cold boot (a wake is 287 ms to 1 s, `docs/system-map.md` and
`docs/evidence/switch-audit-2026-11-03.md:458`), but it binds both servers to
the same CPU, kernel and Firecracker version and keeps the tap subnet
reserved across hosts. Options: never; only between hosts M0 finds
identical. **Default: never; every move cold-boots with the marker.**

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
  (not read; read in station M0), open streams are closed with a hint, and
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
