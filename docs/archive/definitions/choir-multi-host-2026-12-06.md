---
definition_version: 7
readiness: drafted
authority: 'the owner, 2026-12-06 UTC: "we should think about running services on node a, db replication, and how to have more resilient and efficient infra that can survive either machine going down"; "I want to get the infra to a solid state before returning to the app"; "Yes, we should add multihost mission to the campaign". Earlier, 2026-12-02: "Yes multihost goes before app work"; 2026-12-05: "once we get the move from node b to a and back valid, we should be running from node-a, and we should figure out the load balancing config correctly".'
review:
  reviewer: none (drafted; it is reviewed before it authorises red work beyond the stations the owner's own words already cover)
  frozen_ref: none
  verdict: none
  evidence_ref: none
start:
  captured_at: 2026-12-06T02:10Z
  source:
    canonical_ref: origin/main d9bf7f3b2
    deploy_identity: home and site on 8ea0b3302
  what_is_true_now:
  - 'Node A is enrolled as site node-a and runs five computers (the owner''s primary, two accounts of 2026-11-25, the drill account''s and the second test account''s). The paper and every home service (sign-in, the proxy, the tape, PostgreSQL, the model gateway, mail) are on Node B.'
  - 'Built and proved on staging on 2026-12-05 and 2026-12-06: the cold move in both directions; restart in place; home''s watcher restarting a computer that died on the site; a new release delivered in place to an idle computer; the image checksum on several cores (24 to 29 s for 32 GiB, was 158 to 209 s). The copy step is now the long one: 297 and 355 s for 32 GiB.'
  - 'Landed and not yet proved: the deploy job''s last step, by which Node A follows a deploy to home (claim 20261206T0020Z). The service it starts was run by hand once and switched Node A in about 95 s.'
  - 'If Node B is lost, everything is down, the computers on Node A included: they cannot append to the tape, call a model or check a session. If Node A is lost, its computers are down until the owner declares it lost; the rebuild on Node B from the tape and the file store is designed and has never been drilled.'
  - 'Sessions and mail are files on Node B, not rows in PostgreSQL (docs/design/multi-host-2026-12-02.md, station H1). Node B''s own computers reach home''s services directly, not through the relay Node A''s use (station H0).'
  - 'The paper''s image: 128 GiB, about 82 GiB allocated. Two samples on 2026-12-05 found about 6 percent of its non-empty 64 KiB blocks changed in ten minutes, and two thirds of its 32 MiB pieces; what writes is not explained (docs/problems/the-papers-disk-changes-faster-than-explained-2026-12-05.md).'
  - 'Disk, read 2026-12-06: Node B 102 GiB free after the owner approved deleting the moved computers'' old images. Node A 329 GiB free of 952 after a nix collection freed 119; it holds 193 GiB of Node B''s backups, 149 GiB of the agents and runner VMs, 28 guest releases (61 GiB) with no retention job, and about 83 GiB of old images of the two test computers.'
  - 'Nothing fails over by itself and nothing can: two hosts cannot tell a dead peer from a cut link (design, section 2.4).'
  - 'The OVH load balancer does no useful work; the owner accepted the recommendation to cancel it, and cancelling is the owner''s act.'
  worktrees:
  - path: the primary checkout
    status: clean
    class: user_wip
    owner: the owner
    touch: forbidden
    recovery: leave in place
  - path: .lane/trees/inbox-notes
    status: clean
    class: goal_candidate
    owner: the lead of this session
    touch: goal_owned
    recovery: reset to origin/main
  - path: 'the lead''s unlanded lanes from earlier work (deploy-stop-keep, proxy-invalidate, night-flaky, ci-closes-gaps, snapshot-s3-rebase, drive-alert-wording, deploy-floor-50, mh-p1-flake, mh-p3-placement-router)'
    status: unknown
    class: goal_candidate
    owner: the lead of this session
    touch: read_only
    recovery: each is landed or dropped by its own decision, not by this mission
  - path: 'the private clone of Node A''s configuration in the session scratchpad, branch choir-site-move'
    status: clean
    class: goal_candidate
    owner: the lead of this session
    touch: goal_owned
    recovery: pushed to its private remote; re-clone
finish:
  deliver: Either machine can be lost and Choir comes back by a rehearsed act, the paper moves between them with minutes of pause and not an hour, and a deploy no longer interrupts every computer.
  artifact: 'on main and deployed: a move that copies the image while the computer runs; sessions and mail in PostgreSQL; one relay address for home that both hosts'' computers use; a standby of home on Node A (database replica, tape and file store copies) with a switchover command; the deploy run as a two-host sequence; a site that prunes its own releases; and a drill report for each loss.'
  acceptance:
  - action: move the drill account's computer, grown to the paper's image size, from Node B to Node A with the warm move, then the paper itself on the owner's word
    proves: the paper can change host with a pause of minutes
    evidence_class: deployed proof on staging - the move receipts and the measured pause
  - action: switch home by plan from Node B to the standby on Node A and back
    proves: Choir runs with home on either machine, and no acknowledged write or session is lost in a planned switch
    evidence_class: deployed proof on staging - claim 20261206T0210Z, with a rerunnable drill script
  - action: with home on Node B, stop Node A's controller and network to home, declare the site lost, and read the drill account's computer rebuilt on Node B
    proves: losing Node A costs its computers at most the file writes since the last sync
    evidence_class: deployed proof on staging, on the drill account only
  - action: with the standby current, cut Node B off and promote the standby by the owner's act; read sign-in, the drill computer and the tape head
    proves: losing Node B is survived by a manual act in minutes, and what was lost is stated
    evidence_class: deployed proof on staging, in a window the owner agrees, with the paper's pause counted
  - action: land a change that deploys, and read the paper's and the drill computer's availability across it
    proves: a deploy no longer interrupts every computer at once
    evidence_class: the CI run and a probe log across the deploy
  rollback: each station is its own landing and reverts alone. The standby is additive until a switch; a switch is undone by switching back. Until station H2's drill passes, home stays on Node B and nothing depends on the standby.
  landing:
    required: true
    environment: staging
    required_receipts: [pushed_commit, ci, deploy, deployed_acceptance]
value:
  better_means: 'what stops when one machine is lost, and for how long, goes down: today losing Node B stops everything with no way back but a restore from backup, and a deploy or a move of the paper interrupts it for minutes to an hour'
  goodharting_would_be: 'a replica nobody has promoted; a switchover drill that moves an empty test database; a "warm" move measured on a small idle computer and then called ready for the paper; a failover that is automatic and so can run two homes at once; a standby that lags by hours and is called current'
homotopy:
  realism_axis: 'the size and the liveness of what is moved or switched: the drill computer before the paper, a planned switch before an unplanned one, one home service (the database) before all of them, with the same seam (the relay address, the placement row, the signed instruction) at every step'
boundaries:
  mutation_class: red throughout (vmctl, auth and session, tape and evidence, deploy routing); black for deleting any image, backup or database, and for any change at the DNS or the load balancer, each of which is the owner's act
  authority_sources:
  - the owner's words in authority and in owner_rulings
  - docs/design/multi-host-2026-12-02.md and the owner's rulings in it
  - docs/computer-ontology.md, read before any change to VM, candidate or persistent-state behaviour
  - docs/reference/COLD-MOVE.md, the runbook the warm move extends
  - CLAUDE.md, Restarts, Delivery, Review and Safety and hygiene
  must_preserve:
  - a site acts only on home's signed instructions; exactly one host may run a computer at a placement epoch, and the three fences stay
  - nothing fails over by itself while there are two votes
  - a move or a switch never loses an acknowledged tape append
  - 'a crash restart never resumes work, and a planned restart resumes once with a marker'
  - no secret, token, host address or owner address in this repository or in output
  - the paper moves only on the owner's word, and adversarial drills run only on the drill account
  - no deploy to home during a move or a switch
  excluded:
  - automatic failover and the third vote (a later decision that spends money)
  - the Mac as a site (station A1 of the design; it goes with computer use)
  - backups in a third place (station I2 of the infrastructure mission)
  - a second public edge and the load balancer
  - any change to the phone app
  protected_surfaces:
  - vmctl, the mover and the image store
  - auth and session
  - the tape and its head
  - PostgreSQL control and graph
  - deploy routing and the deploy job
stations:
- id: W1
  name: the warm move
  scope: 'the mover copies the image while the computer runs, in passes that compare small blocks (64 KiB class, per the samples), then holds the computer and copies only what changed since; the receipt records the pause. The cold move stays as the fallback and as the last pass.'
  class: red
  review: two seats
  depends_on: []
  carrier: '6b8320444 (the checksum on several cores) and d4effca48 (the warm copy); a 32 GiB computer is down 86 to 88 seconds in a move, was 344 to 406'
  status: proved
- id: W2
  name: the paper moves
  scope: 'a rehearsal of W1 on the drill account''s computer grown to the paper''s size and written to at the paper''s rate, then the paper, on the owner''s word, in a window the owner picks'
  class: red, and the owner's act for the paper
  review: none beyond W1's; the rehearsal is the proof
  depends_on: [W1]
  carrier: 'no rehearsal at size (Node B had no room to receive a test image of 128 GiB; the owner said to go). Move 2e60b3353c5b copied the image for 32 minutes and stopped at the hold because the paper was busy; it never paused (docs/problems/a-move-learns-the-computer-is-busy-only-after-the-copy-2026-12-06.md). Move 28b49bc9282f, with the busy override, reused that copy: placed on node-a at epoch 2 at 06:39 UTC, equal checksums, down 384 seconds (checksum 136, copy and delta after the hold 207, start 31)'
  status: proved
- id: N1
  name: a site keeps itself clean
  scope: 'release retention on a site (Node A holds 28 releases and prunes none); the old images a move leaves behind listed by an operator command, and removed only by an explicit act'
  class: red
  review: two seats
  depends_on: []
  carrier: none yet
  status: superseded
  superseded_by: "station N1 of docs/definitions/choir-durable-hosts-2026-12-08.md (a server keeps itself clean); not built here"
- id: N2
  name: Node A follows a deploy, proved
  scope: 'the deploy job''s last step seen green on a real deploy, and its failure seen by someone: a failed follow raises the same alert a failed deploy does'
  class: red
  review: two seats for the alert
  depends_on: []
  carrier: 'd9bf7f3b2 (the step); seen green on the deploy of d4effca48 (claim 20261206T0020Z, true). The alert on a failed follow is not built; from 2026-12-08 it belongs to station N1 of docs/definitions/choir-durable-hosts-2026-12-08.md'
  status: landed
- id: L1
  name: the loss of Node A, drilled
  scope: 'the owner''s "declare lost" act for a site and the cold recover of its computers on another host from home''s state, drilled on the drill account; what is lost is measured and written down'
  class: red
  review: two seats
  depends_on: []
  carrier: none yet
  status: superseded
  superseded_by: "stations B3 and U2 of docs/definitions/choir-durable-hosts-2026-12-08.md: a computer rebuilt from S3 alone, and a lost server drilled with a promotion; the 'declare lost' act and the rebuild on Node B were not built here"
- id: H1
  name: sessions and mail into PostgreSQL
  scope: 'the session store and the mail store move from files on Node B into the control database, so that replicating the database carries them'
  class: red
  review: two seats
  depends_on: []
  carrier: none yet
  status: superseded
  superseded_by: "none: the owner, 2026-12-08, 'it sounds better to keep the SQLite files as SQLite rather than moving them to Postgres'; the files are replicated as SQLite by station U1 of docs/definitions/choir-durable-hosts-2026-12-08.md"
- id: H0
  name: one address for home
  scope: 'Node B''s own computers reach home''s services through the relay that Node A''s use, so home is one address that can point at either machine'
  class: red
  review: two seats
  depends_on: []
  carrier: none yet
  status: superseded
  superseded_by: "station D1 of docs/definitions/choir-durable-hosts-2026-12-08.md (revision 4 of hosts as peers, which removes home as one address); not built here"
- id: H2
  name: the standby home and the switchover drill
  scope: 'PostgreSQL streaming replication to Node A; the tape and the file store copied continuously; a measured lag that is alerted on; one switchover command with its refusals; the planned switch there and back, then the unplanned promotion, drilled'
  class: red
  review: two seats, and the owner for the drill window
  depends_on: [H3, H4, H5, H6, W2]
  carrier: 'none yet; the route is in docs/design/multi-host-2026-12-02.md, section "The route to Node A as home (2026-12-06)". H1 and H0 are no longer in its way: a planned switch copies the session and mail files while their services are stopped'
  status: superseded
  superseded_by: "stations U1 and U2 of docs/definitions/choir-durable-hosts-2026-12-08.md (a unit with a follower and a signed epoch; a lost server drilled); the standby, the switchover command and the planned switch were not built or run. Its conjecture's claim 20261206T0210Z is settled lapsed"
- id: H3
  name: the home site's id is configuration
  scope: 'placement.HomeSiteID is a constant, "node-b", used in the mover, the placement gate, the watcher, the site controller and the proxy; it becomes a value each controller is given, so that either machine can be home'
  class: red
  review: two seats
  depends_on: []
  carrier: '5aac89f3c, deployed 05:28 UTC: which site is home is the one home-role row of the sites table; staging shows node-b holding it under the index sites_one_home, both controllers started, Node A followed'
  status: proved
- id: H4
  name: home's services in a shared module
  scope: 'the services of home leave nix/node-b.nix for a shared module, as the site module left it, with Node B''s built system unchanged as the proof'
  class: red
  review: two seats
  depends_on: []
  carrier: 'b1db6e58f: nix/choir-home.nix, imported by nix/node-b.nix; both systems evaluate to the same derivation as before. The module still carries Node B''s public names and lists (its header and the change entry name them): parameterising those is part of H5'
  status: proved
- id: H5
  name: the role is data on the host
  scope: 'which role a host plays (home or site) is read from a file on the host at start, not fixed when its system is built; home''s services start only where the file says home; the database''s setup units do nothing on a standby'
  class: red
  review: two seats
  depends_on: [H4]
  carrier: 'lane home-role, in its fourth review: the module applies only on a home and takes the host''s facts as options. The site form of Node B and the switch plan are a draft on branch home-role-site-form, held by docs/problems/a-host-in-its-site-form-is-flipped-back-by-the-next-deploy-2026-12-06.md (the role stays fixed at build; each host is to carry both forms). From 2026-12-08 the site form and the switch plan are dropped with the planned switch of home; what landed stays'
  status: landed
- id: H6
  name: the tunnel carries home either way
  scope: 'the tunnel module lets a host on nftables be home (it refuses that today), and opens the database port to the peer''s tunnel address only'
  class: red
  review: two seats
  depends_on: []
  carrier: '8ea0b3302, deployed 05:57 UTC with no host setting the option (both systems the same derivation); the firewall rules and the database listener are first loaded on a host at H2'
  status: landed
- id: R1
  name: the deploy as a two-host sequence
  scope: 'the deploy refreshes one host''s computers while the other serves, and home''s services restart without every computer refusing at once (design, section 9.1)'
  class: red
  review: two seats
  depends_on: [H2]
  carrier: none yet
  status: superseded
  superseded_by: "station T1 of docs/definitions/choir-durable-hosts-2026-12-08.md (deploys one server at a time), later; not built here"
decisions_for_the_owner:
- id: D1
  question: When does the paper move to Node A?
  why: It is the last computer on Node B and the one whose pause readers see.
  options: after the warm move is rehearsed at its size; now, cold, with about an hour down; not until the standby exists
  default: after W2's rehearsal, on the owner's word
- id: D2
  question: May the old images of the two test computers on Node A (about 83 GiB) be deleted?
  why: They are what a move away leaves behind; the owner's approval of 2026-12-05 was for Node B.
  options: delete; keep
  default: keep
- id: D3
  question: Once the standby is drilled, which machine is home?
  why: The owner said "we should be running from node-a"; Node A also holds Node B's backups, so home on Node A puts home and its only backup on one machine until backups have a third place.
  options: home moves to Node A after backups have a third place; home moves to Node A at once; home stays on Node B with Node A as standby
  default: 'answered 2026-12-06: Node A becomes home once the standby is drilled (owner_rulings)'
- id: D4
  question: Is a third vote bought, so that failover can be automatic?
  why: With two machines a switch must be a person's act; a small witness would remove that and costs money.
  options: no, manual switchover; a small rented witness; a third full server
  default: no third vote; switchover is manual
- id: D5
  question: What window may the unplanned-loss drill of Node B use?
  why: It takes the paper and sign-in down for the minutes the promotion takes.
  options: a named night; never on the live system, only on a copy
  default: not run until the owner names a window
owner_rulings:
- on: 2026-12-06
  decision: the paper moves to Node A
  said: "yes, do the paper move. everything is a go"
  read_as: 'the move of the paper now, on the estimate, with no rehearsal at size. The lead also read it as covering the busy override after the first move stopped at the hold: a deploy already restarts the paper while busy by standing policy. Not read as leave to delete anything.'
- on: 2026-12-06
  decision: downtime for a major change, and the night's work
  said: 'Note that <20 mins downtime is unfortunate but acceptable for major feature upgrades currently. But for now I''m going to bed. I''ll let you take care of the rest. And again, be aggressive. We can be liberal using tokens. (and) And ofc keep going with the campaign if you complete with time to spare before I re-engage'
  read_as: 'a planned change may take the product down for up to twenty minutes, so the switch of home is designed as a cold procedure on shipped snapshots (docs/design/planned-home-switch-2026-12-06.md) and needs no hot standby. Not leave to delete data, switch home, change DNS or touch mail without the owner; those keep their own rulings.'
- on: 2026-12-06
  decision: transcription as a sandboxed host service first
  said: 'Maybe we should do it as you said. (...) if it makes sense to build it as a sandbox service first, and therefore we can get it running tomorrow when I wake up, then it is what it is. But yeah, definitely got to accelerate running VMs on the choir platform. (and, on the key) Just do whatever you need to make it work.'
  read_as: 'the worker runs as a hardened unit on Node B now (lane podcast-service), written as a module a service VM imports later; the service VM kind is built in parallel. The lead minted a key for the worker alone (scopes read:runtime, write:runtime) and placed it on Node B host to host.'
- on: 2026-12-06
  decision: services run as platform VMs, the general case, on both hosts
  said: "We just need to accelerate running arbitrary VMs in the Choir platform on Node A and Node B. I don't want a special case. We just need to build the general case."
  read_as: 'no host service for transcription on Node B (the lead had started one; stopped). The service VM kind (docs/design/service-vm-kind-2026-11-28.md) is accepted and is built next, re-grounded in the two-host code first; the transcription worker is packaged as a guest module and waits for it.'
- on: 2026-12-06
  decision: the window on Node B for the move of home's state, and the paper's old image
  said: "Yes I pre-approve. And delete paper old image."
  read_as: 'the lead may take home down for about fifteen minutes to move its state into one subvolume when the change is reviewed and rehearsed, outside 02:30 to 03:00 UTC, without asking again. The paper''s superseded image on Node B (128 GiB apparent, both links) was deleted the same hour: Node B free 91 to 218 GiB.'
- on: 2026-12-06
  decision: faster landings
  said: "yes, do changes 1-4"
  read_as: 'a design through both seats before a builder starts; the gates run while the reviewers read; seat 2 gets its long limit from the start; lane branches are checked on GitHub Actions (lane ci-lane-checks)'
- on: 2026-12-05
  decision: the old images on Node B
  said: "Delete them"
  read_as: the nine superseded images of the five moved computers on Node B, done the same hour; not the images on Node A (D2)
- on: 2026-12-05
  decision: zero downtime for the paper
  said: "Some downtime in the short term is acceptable if we build this long term capability for the paper"
  read_as: build the warm move (W1) rather than move the paper cold now
- on: 2026-12-06
  decision: the lead's recommendations on the warm move, Node A's deploys and the load balancer
  said: "I accept your recommendations"
  read_as: 'the warm move is built with the paper as its first real use; Node A is deployed by push from GitHub Actions; the load balancer is cancelled by the owner'
- on: 2026-12-06
  decision: D2
  said: "Yes, delete the removable stuff"
  read_as: 'the two things the lead had listed as removable on Node A with the owner''s word: the old images of the two test computers and the unused guest releases. Done the same hour (docs/changes/2026-12-06-node-a-disk-cleared-of-what-it-did-not-need.md).'
- on: 2026-12-06
  decision: D3, and the shape of the two hosts
  said: "My goal is to get it so that both hosts are functionally equivalent. We have all this running on both... we can kind of flip it where Node A becomes primary and Node B has a backup of critical data, but like we don't need a backup of the whole paper. You know, we can be fine for the next week or two just with the RAID mirroring... we should be able to have these two live systems for resilience and then use my external disk as an offsite backup. I think that's the most efficient configuration currently until we get a third server."
  read_as: 'Node A becomes home once the standby is drilled, without waiting for a third place for backups; each host can run everything the other does; Node B then keeps a copy of the critical data (the databases, the tape, keys and secrets) and not of computers'' images; the offsite copy is the owner''s external disk, the owner''s act. For the week or two until then the drives'' mirror is accepted as the protection of the images.'
- on: 2026-12-06
  decision: Node B's backups on Node A
  said: "Node B's backups, we should be able to get rid of that once we get the paper running on Node A"
  read_as: 'the 193 GiB backup repository on Node A is deleted after the paper runs on Node A and Node B holds the critical-data copy; not before'
- on: 2026-12-06
  decision: the agents and runner VMs on Node A
  said: "we should be able to get rid of the agents and runner VMs as they are and all their data, and we'll be able to make new ones just with the Choir platform eventually"
  read_as: 'both hand-made VMs and their disks (149 GiB, and their memory) are removed now; the builder and the lander come back as service VMs the platform places'
- on: 2026-12-06
  decision: storage and the next day
  said: "I want to be a little more aggressive on the storage so that we have room to bring in more users. And also, we need to get our builder and lander running as VMs and the transcription service as a VM. And I think we can get all this done in the next 12, 24 hours."
  read_as: 'the order of work for the next day: the paper on Node A, home on Node A with Node B able to take over, then the builder, the lander and transcription as service VMs (stations of the infrastructure mission K4)'
- on: 2026-12-06
  decision: this mission
  said: "Yes, we should add multihost mission to the campaign"
- on: 2026-12-06
  decision: landings may be batched, red ones included
  said: 'Yes I approve batching, even for red'
  read_as: 'a train of separately reviewed commits, red included, may share one CI run and one deploy. Each commit still carries its own review and trailers, its change entry, its precommitted claim and its deployed proof. Said at about 23:59 UTC.'
- on: 2026-12-07
  decision: the busy override for the paper's move back to home, and speed
  said: 'Yes, use the busy override and whatever else you need. We really need to accelerate and aggressively attack and achieve this. (and, earlier the same hour) make sure all this is documented, because we really need to make sure that we actually can move the paper to Node A.'
  read_as: 'the lead may use allow_busy to move the paper back to home after it published nothing for twenty hours on the site (docs/problems/the-paper-published-nothing-for-twenty-hours-on-a-site-2026-12-07.md), and making the paper able to live on a site is now first-rank work in this mission. Not read as leave to delete data, switch home, change DNS or touch mail.'
- on: 2026-12-08
  decision: this mission is superseded; home is removed or minimized and the tape does not travel
  said: "I wonder if the concept of home can just be gotten rid of entirely or really minimized. Because the point is definitely not to be like moving the tape back and forth between machines, per se."
  read_as: 'said after "In other words, is the home concept itself the problem?" and with "I think the point is that between those three servers, we should be able to be resilient to downtime and, durable with respect to user data" (docs/design/owner-direction-three-hosts-and-a-minimal-home-2026-12-08.md). The finish of this file ("a standby of home on Node A ... with a switchover command") is no longer the wanted artifact: the planned switch of home, the one-time move of home''s state and the subvolume shipping stop. What was proved or landed here stays so. The successor is docs/definitions/choir-durable-hosts-2026-12-08.md.'
- on: 2026-12-08
  decision: H1 is not built
  said: "it sounds better to keep the SQLite files as SQLite rather than moving them to Postgres."
- on: 2026-12-08
  decision: D4, the third vote
  said: "another idea is that maybe we dont need a full third server, but a micro aws box for routing plus s3 for cold storage???"
  read_as: 'then "This seems like a workable architecture". A small rented witness and object storage, not a third server. Promotion stays a person''s act in the successor.'
now:
  status: superseded
  slice: 'none. Superseded on 2026-12-08 by the owner''s direction (owner_rulings). Proved here and kept: W1, W2, H3, H4. Landed here and kept: N2, H5, H6. Superseded with a named successor: N1, L1, H1, H0, H2, R1. Work in motion on 2026-12-08 that the successor takes: lanes site-cut-ac, snapshot-alarm and notice-behind'
  source_ref: origin/main ae96e596f
  deploy_identity: 'the paper''s guest on 2a7d6aadf (read 2026-12-08 04:26Z); home''s and the site''s host services unknown'
  candidate:
    id: none
    state: none
    ref: none
    base: none
    digest: none
    scope: []
  conjecture:
    id: MH-1
    calibration_claim: 20261206T0210Z-a-planned-switch-of-home-to-node-a-and-back-loses-nothing
    claim: 'a standby built from stock parts (PostgreSQL streaming replication, a copied tape and file store, sessions in the database, one relay address) is enough for a planned switch that loses nothing, with no new consensus machinery'
    test: the switchover drill of H2, there and back, with the tape head, a live session and the drill computer read before and after
    edge: missing_oracle
    delta_o: 'a write probe that appends to the drill account''s tape once a second across the switch and is read back from the new home: it turns "nothing seemed lost" into a count'
    scope_if_supported: none; the drill was never run
    status: superseded
    evidence_refs: ['the claim is settled lapsed: the owner stopped the switch before any standby existed']
  decision:
    what: 'stop: the mission''s identity changed. Hosts are peers, with a witness and object storage; home is removed or cut to the least that must be in one place'
    kind: purpose
    status: settled
    evidence_ref: docs/design/owner-direction-three-hosts-and-a-minimal-home-2026-12-08.md
    owner_ratification_ref: 'the owner''s words of 2026-12-08 in owner_rulings'
  belief:
    believed_state: 'two servers run computers and a computer can be moved between them warm (W1, W2); home is still one machine, Node B, with no standby; the paper went back to home on 2026-12-07 after publishing nothing for twenty hours on the site, and took its first snapshot in eleven days at 04:42Z on 2026-12-08; the shipping code (internal/stateship) is on main and no plan uses it'
    main_uncertainty: 'whether train 3 and the paper''s publication probe, in motion on 2026-12-07, landed: unknown to the author of this settlement'
    next_observation: 'none for this file; see the successor''s now card'
  blocker_or_risk: none for this file; the loss of Node B still stops everything until the successor's stations U1 and U2 are proved
  next_action: 'none; run docs/definitions/choir-durable-hosts-2026-12-08.md'
---

# Multi-host: either machine can be lost

Standing: superseded | kind: happened | scope: in part | settled-by: owner 2026-12-08, quoted in docs/design/owner-direction-three-hosts-and-a-minimal-home-2026-12-08.md | replaced-by: docs/definitions/choir-durable-hosts-2026-12-08.md

## Superseded on 2026-12-08

The owner's direction of 2026-12-08 changed what this mission is for. It
aimed at a standby of home on Node A and a switch of home between the two
machines. The owner asked "is the home concept itself the problem?" and
then directed that home be "gotten rid of entirely or really minimized",
that the tape not travel between machines, and that the servers together be
"resilient to downtime and, durable with respect to user data". Continuing
here would build the wrong artifact, so this file is settled `superseded`,
not complete: its last three acceptance items (the planned switch, the loss
of Node A drilled, the loss of Node B survived) were never run.

What stays true: the warm move (W1) and the paper's move (W2) are proved;
which site is home is a row (H3) and home's services are a shared module
(H4), both proved; Node A follows a deploy (N2), the role is data on the
host (H5) and the tunnel carries home either way (H6), all landed. The six
stations that were pending are each marked superseded with the station that
takes the need over, in
[durable hosts](../../definitions/choir-durable-hosts-2026-12-08.md). The text below is the
mission as written on 2026-12-06 and is not revised.

The design is [multi-host-2026-12-02](../../design/multi-host-2026-12-02.md);
this file is the mission that builds its later stations, with two additions
the first week on Node A showed were missing (N1, L1) and the warm move the
paper needs.

The order is the owner's, 2026-12-06: infrastructure solid before the app.
Within it the lead's order is: the warm move and the paper (W1, W2), the
site's housekeeping and the loss drill for Node A (N1, N2, L1), which need
nothing else, then the standby (H1, H0, H2), then the two-host deploy (R1).
W1, N1, L1, H1 and H0 do not depend on each other and run in parallel lanes.
