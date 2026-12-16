---
definition_version: 7
readiness: drafted
authority: 'the owner, 2026-11-28: "I''m looking to get the infrastructure changes (eg node a as choir infra; mike and builder/lander as a vm) happening after exact, before we return into fixes and feature for autoradio"; and 2026-11-27 (docs/inbox.md, Node A and hosts): "we should upgrade the platform so that in addition to running choir VMs, we can run arbitrary VMs inside the choir platform, including builder and lander, or utilities like podcast transcription or whatever"; "we should loo[k] to make node a a choir host very soon"'
review:
  reviewer: none (drafted; it is reviewed before it authorises red work)
  frozen_ref: none
  verdict: none
  evidence_ref: none
start:
  captured_at: 2026-11-28T16:19Z
  source:
    canonical_ref: origin/main 94407bbc7
    deploy_identity: staging on 7108e9194, from the landing queue's report at 2026-11-28T16:10Z
  what_is_true_now:
  - 'Everything in this receipt was read from files on 2026-11-28 (docs/evidence/infrastructure-start-facts-2026-11-28.md). No live host was looked at. Each fact is from a config file, from code, or is a document''s claim, and the evidence file says which.'
  - 'Node A is declared in the Mike repository (~/Dev/mike, infra/node-a), not in this one: the Nix builder key, the agents VM (8 cores, 10 GiB; it holds the owner''s Claude login and a GitHub token), the backup target (a restic rest-server, append-only), and Mike''s own staging stack, vault, gate and workstation VMs. This repository stopped deploying Node A on 2026-10-09 and keeps a stale copy of the backup module.'
  - 'A landing-test runner VM for Node A exists only on an unpushed branch of the Mike repository (infra/node-a-in-line-2026-11-14). A handoff note says that branch equals what Node A runs. Whether it is deployed, and whether landings use it or the agents VM, is unknown.'
  - 'If Node A is down: CI is unaffected (every workflow runs on GitHub-hosted runners) and deploys still reach Node B, which then builds locally under a 6 to 7 GiB cap on its nix daemon. Landing stops, because scripts/land runs the suites over ssh on the agents VM. The nightly backup fails, because Node A is the only backup target.'
  - 'Backups: Node B runs restic nightly at 02:30 UTC to Node A over a restricted ssh forward: dumps of the control and graph databases, the tape, the sqlite stores and snapshots, and the disk images of the paper computer and the owner computer only. The only recorded restore drill is 2026-10-20, before the move to PostgreSQL. A problem record of 2026-11-20 says the weekly prune had failed since 2026-11-15 with the repository at 211 GiB of a 450 GiB quota; no record says it was fixed.'
  - 'vmctl knows one kind of VM. VMKind has the single value interactive (internal/vmctl/ownership.go:85-89), and a VM''s record requires a computer id, a user id, a desktop id and a credential. Ownership is one file, ownerships.json. No code for a long-running VM with no tape exists, wired or unwired; "leased leaf VM" appears only in the draft plan.'
  - 'A host is not a thing in code: no host record, host key or writer lease. Single-host assumptions were found in nix/node-b.nix (the host name, PostgreSQL on localhost, one backup host), cmd/vmctl/main.go (one ownership file), the proxy''s execution identity, CI (one deploy host and key) and the 1,186-line deploy script. The design that names host records and leases (docs/design/resource-fabric-2026-10-31.md) was accepted by the owner on 2026-10-31 and is not built.'
  - 'Mike is a fork of an open legal-chat product: a Node backend with PostgreSQL, an auth service, object storage, Redis, a worker and a frontend, with each chat in a per-account workstation VM and a vault of about 1,960 lines of TypeScript. It is paused, 494 commits ahead of and 362 behind its upstream as of 2026-10-30. Two of its workstations (ws-03, ws-04) were assigned to accounts on 2026-10-13.'
  - 'Node A''s memory is oversubscribed by its own config: about 40 GiB of guests on a 31.9 GiB host, per the out-of-memory problem record.'
  - 'docs/archive/node-a-shared-host.md is marked governing and is stale: it says Node A carries only the builder.'
  worktrees:
  - path: .lane/trees/infra-mission
    status: clean
    class: goal_candidate
    owner: the lead of this session
    touch: goal_owned
    recovery: lane rm infra-mission after it lands
  - path: ~/Dev/mike, including its unpushed branch infra/node-a-in-line-2026-11-14
    status: unknown
    class: other_agent_wip
    owner: the owner and the Mike sessions
    touch: forbidden
    recovery: read only; a station copies files out of it into this repository and never edits or pushes it
finish:
  deliver: Node A is a Choir host declared in this repository, the platform can run a long-running VM that is not a person's computer, and the builder, the lander and Mike each run as one.
  artifact: 'on main: Node A''s system config; a second VM kind in vmctl with its boot path, admission and refresh rules; the landing suites running in a service VM the platform placed; backups in a place that is neither Node A nor Node B, with a restore drill dated after the move'
  acceptance:
  - action: restore the newest off-host backup from the third place into scratch space and load both databases
    proves: the platform's data survives the loss of Node B and of Node A at once
    evidence_class: a restore drill report dated after the backup target moved
  - action: deploy Node A from this repository's nix at a commit on main, and read the deployed generation on the host
    proves: Node A's config is ours, in a private place, and what runs is what is declared
    evidence_class: the host's own generation and the commit it names
  - action: ask vmctl on staging to start a service VM, restart vmctl, deploy, and read the VM's state after each
    proves: a VM with no computer id, owner or tape boots, survives a restart and a deploy, and is not refreshed or reaped as a computer would be
    evidence_class: a deployed proof on staging that leaves a rerunnable script
  - action: land a lane whose suites ran in a service VM the platform placed, with the agents VM on Node A stopped
    proves: landing no longer depends on a hand-made VM on one host
    evidence_class: the landing queue's report and the CI run
  - action: open Mike's chat against a Mike backend running in a service VM on a Choir host
    proves: Mike is a tenant of the platform and not a second system on Node A
    evidence_class: the owner's verdict
  rollback: each station is its own landing and reverts alone; Node A's present config stays deployable from the Mike repository until station I3's deployed proof; the backup to Node A keeps running as a second copy until the third place has passed a restore drill
  landing:
    required: true
    environment: staging
    required_receipts: [pushed_commit, ci, deploy]
value:
  better_means: 'the number of things that stop when one machine is lost goes down: today losing Node A stops landings and backups, and losing Node B stops everything; and the number of hand-made machines outside the platform goes to zero'
  goodharting_would_be: 'a service kind that is a computer with its checks commented out; a "host" that is a second copy of the deploy script; a backup moved with no restore drill; Node A''s config copied into this repository while the Mike copy is still the one deployed; a lander VM that works once by hand and is not placed by the platform'
homotopy:
  realism_axis: 'one tenant at a time on the real mechanism: the service kind is proved with the smallest real tenant (the landing suites) before Mike; Node A becomes a second independent host with nothing moving between hosts before any design for state that moves (that is the second-host mission, version 1.6)'
boundaries:
  mutation_class: red throughout (vmctl, deploy routing, backups); black for any step that deletes a backup repository or re-images a host, which is the owner's act
  authority_sources:
  - the owner's words of 2026-11-27 and 2026-11-28 in docs/inbox.md
  - CLAUDE.md, Restarts, Delivery and Safety and hygiene
  - docs/computer-ontology.md, read before any change to VM kinds
  - docs/design/resource-fabric-2026-10-31.md, for the host record and lease it names
  - docs/evidence/infrastructure-start-facts-2026-11-28.md, for what was read
  must_preserve:
  - a person's computer boots, refreshes and is backed up exactly as today; the service kind adds a path and changes none
  - 'a crash restart never resumes work, and a planned restart resumes once with a marker: a service VM gets the same rule, stated for its kind'
  - no secret, token, host address or owner address in this repository or in output; the agents VM's logins are moved by the owner or not at all
  - the Mike repository is read only from here
  - Node B stays able to build and deploy with Node A absent
  - spending the owner's money (rented storage, rented compute) is an owner act
  excluded:
  - state that moves between hosts, writer leases and the host key (the second-host mission, version 1.6); this mission makes Node A independent, not a failover
  - the transcription and pictures services themselves (their own mission; they are the first users of the service kind after the tenants here)
  - the platform's secrets vault and the people's credentials vault (their own missions), beyond what Mike as a tenant forces a decision on
  - zero-downtime deploys
  - any change to the phone app
  protected_surfaces:
  - vmctl and the boot path
  - deploy routing and the deploy gate
  - backups and their keys
  - the route authority
stations:
- id: I0
  name: the facts on the live hosts
  scope: 'read-only, on Node A and Node B: the deployed generation of Node A against Mike main and the unpushed branch; memory and disk; whether the runner VM exists and which VM landings use; the last backup, the last prune, the repository size; where Mike''s own backups go; whether ws-03 and ws-04 hold account data. Result in the evidence file; docs/archive/node-a-shared-host.md corrected or archived'
  class: green
  review: none
  depends_on: []
  carrier: 'first pass in docs/evidence/infrastructure-start-facts-2026-11-28.md, "Looked at on the hosts": the runner VM is deployed, last night''s backup succeeded, the prune works again (160 GiB). Left: Node A''s generation against the branches, which VM landings use, Mike''s backups, the two workstations'
  status: working
- id: I1
  name: the backup is proved before it is moved
  scope: 'a restore drill of the newest snapshot into scratch space, with both databases loaded and checked; the prune repaired if it still fails; the provider-keys exclusion confirmed in a real snapshot; the drill left as a script that reruns'
  class: red
  review: two seats for any change to the backup units
  depends_on: [I0]
  carrier: 'docs/evidence/infrastructure-start-facts-2026-11-28.md, ''The restore drill'' (the existing drill''s pg and tape pieces passed on last night''s snapshot; the prune is working; left: the two dumps loaded into a running PostgreSQL, which needs tens of GiB that Node B should not lend unattended, and the drill''s false alarm when no deletion ledger exists)'
  status: working
- id: I2
  name: backups in a third place
  scope: 'a second restic target that is neither host, on the same append-only protocol, filled and drilled; Node A stays a second copy until the drill passes. Waits on the owner for the place and the spend (N2)'
  class: red
  review: two seats
  depends_on: [I1]
  carrier: none yet
  status: pending
- id: I3
  name: Node A's config comes home
  scope: 'the choir-prefixed modules and the host''s base config copied from the Mike repository (the branch I0 finds deployed) into this repository''s nix, with a nix eval in CI and a deploy path like Node B''s gate; Mike''s own modules stay where they are and are imported or left running by the owner''s ruling (N1, N3); memory brought under the host''s size'
  class: red
  review: two seats
  depends_on: [I0]
  carrier: none yet
  status: pending
- id: I4
  name: the service kind, designed
  scope: 'one design document, read against docs/computer-ontology.md and the resource-fabric design: what a service VM is (long-running, no tape, no owner session), its record, who may start one, its restart and refresh rules, its secrets, its network and its backup, and each check in vmctl and the proxy that today pins a VM to a computer; a panel reads it before any code'
  class: green
  review: a panel (skills/agentic-consensus), then the owner
  depends_on: []
  carrier: docs/design/service-vm-kind-2026-11-28.md (written and revised after a five-member panel, all REVISE and all for the same shape; the owner has not read it)
  status: working
- id: I5
  name: the service kind, built
  scope: 'the service VM as the design has it (a new platform object with its own record and launch path, not a second kind of computer; the first wording here, a second VMKind, is corrected by the design), behind no switch; waits for the owner to accept the design; proved on staging with a VM that does nothing but answer a health check through a restart and a deploy'
  class: red
  review: two seats
  depends_on: [I4]
  carrier: none yet
  status: pending
- id: I6
  name: the lander is the first tenant
  scope: 'the landing suites run in a service VM the platform placed (the mirror push, no credential in the VM, the cache); scripts/land points at it; the agents VM on Node A is no longer needed for a landing. The batched lander itself stays with the docs transform'
  class: red
  review: two seats
  depends_on: [I5]
  carrier: none yet
  status: pending
- id: I7
  name: Node A runs vmctl
  scope: 'Node A as a second, independent Choir host: its own vmctl, ownership file, routes and deploy, with every single-host assumption in the start receipt either given a host name or shown not to matter for an independent host; nothing moves between hosts'
  class: red
  review: two seats
  depends_on: [I2, I3, I5]
  carrier: none yet
  status: pending
- id: I8
  name: the builder is a tenant
  scope: 'the Nix builder Node B uses runs as a service VM, on whichever host has room, with Node B still able to build alone'
  class: red
  review: two seats
  depends_on: [I5, I7]
  carrier: none yet
  status: pending
- id: I9
  name: Mike is a tenant
  scope: 'Mike''s backend in a service VM on a Choir host, its vault and its workstations decided by the owner''s rulings (N4, N6); the upstream drift triaged first'
  class: red
  review: two seats, and the owner
  depends_on: [I5, I7]
  carrier: none yet
  status: pending
decisions_for_the_owner:
- id: N1
  question: Is Node A given over wholly to Choir, or do Mike's staging stack and workstations stay on it until Mike is a tenant?
  why: It decides how much of Node A's memory and disk the first stations can use, and whether I3 touches Mike's modules at all.
  options: Mike's stack stays until I9; Mike's stack is stopped now, since Mike is paused; Mike's stack moves elsewhere first
  default: Mike's staging and workstations stay as they are until I9
- id: N2
  question: Where is the third place for backups, and what may it cost a month?
  why: Node A is today's only backup target and is the machine being repurposed; rented storage spends the owner's money.
  options: a rented object store; a rented storage box; a machine the owner already has
  default: none is bought; I1 proves the present backup and I2 waits
- id: N3
  question: May Node A's config move from the public Mike repository into this private one, with the unpushed branch taken as the truth if I0 finds it deployed?
  why: The config is in a public repository, part of it is on a branch that exists on one Mac, and a handoff note says to keep it unpushed for that reason.
  options: yes, into this repository's nix; a new private repository for hosts; it stays in Mike
  default: yes, into this repository, copied and never edited in place
- id: N4
  question: Do the two Mike workstations assigned to accounts (ws-03, ws-04) hold data that must be kept, and whose is it?
  why: The draft plan says "the two workstations that hold account data are decided" before Node A changes role, and no document says what decided means.
  options: kept and backed up; exported to their people and removed; removed
  default: left exactly as they are
- id: N5
  question: Does "Node A as choir infra" mean a second independent host that runs its own computers and service VMs, with nothing moving between hosts?
  why: Anything more (failover, state that moves) is the second-host mission and is months, not days.
  options: independent host now and movement later; wait for the second-host design; Node A runs service VMs only and no people's computers
  default: an independent host, service VMs first, people's computers only by a later ruling
- id: N6
  question: Does Mike run as its own service VM, or inside a Choir computer as a chat client of it?
  why: The draft plan says both in different places, and the first needs the service kind while the second needs the vault ported.
  options: a service VM first; inside a computer; Mike stays paused and is not moved by this mission
  default: a service VM first, after the lander and the builder
- id: N7
  question: May the agents VM's logins (the owner's Claude login and a GitHub token) be re-created in a service VM, or does the lander stay credential-free with the push made from the lead's Mac?
  why: A VM the platform places that holds the owner's logins is a different risk from one that only runs tests.
  options: credential-free lander, push from the Mac; the owner re-creates the logins in the new VM
  default: credential-free
- id: N8
  question: Does account deletion, which the App Store expects, stay ahead of this mission?
  why: The owner's order puts infrastructure before Autoradio fixes and features; account deletion is the one 1.1 item with an outside deadline.
  options: account deletion first; in parallel in its own lane; after
  default: in parallel in its own lane, since it shares no files with this mission
owner_rulings:
- on: 2026-12-01
  decision: Mike's long-term shape (N6)
  said: "The long term Mike design is as an appagent inside a choir computer."
  read_as: 'later, Mike is an app with its agent inside a person''s Choir computer, registered like the other package desks, and not a host-side service that uses the computer as a workstation. Mike as a service machine (I9) is the step for now and is built so that nothing in it has to survive the move. The scoping of 2026-12-01 assumed the host-side shape and is corrected.'
- on: 2026-12-01
  decision: N3, N6, N7, N8, the vaults, and the old copy on the drive
  said: "Yes, delete the older copy on the drive, so it just has to hold the incremental backup and doesn't get nearly full. The drive is quite slow but it's ok for now. Can move node a config to new private repo. Mike as service machine vs chat client of choir computer? Hmm, I want the latter but the former seems easier. Scope out the latter and what it entails. I think it'll be the former now and the latter later. The vault is key infra. Choir needs that too anyway. Both vaults. Remember. Mac never sleeps so I think it's fine if signing key for deploys is only on it. We already setup account deletion for App Store. We are in the App Store already."
  read_as: 'N3: Node A''s config goes to a new private repository, not this one, which is public. N6: Mike returns as a service machine now and becomes a chat client of a Choir computer later; the later shape is scoped in writing first. N7: the credential that can write to main stays on the Mac alone. N8 is closed: account deletion landed in ed89268fa and its route answers on staging (seen 2026-12-01). Both vaults (the platform''s secrets and people''s credentials) are missions to author, not later options. The copy of 2026-11-24 on the drive was deleted the same day after a check that Node B still holds every tape folder with at least as many files, more capture bodies and all 44 chunk folders; the torn paper database and the evidence folder on the drive were left.'
- on: 2026-12-01
  decision: the lander, GitHub Actions, and user apps (the design's questions 1 and 2)
  said: "Idc whether we stop landings on agents vm on node a or not. Can use it or the Mac intelligently. Also we should be using GitHub actions more. That's one of our plans right? Should accelerate that. I don't think we should run the lander on node b. Not if we don't have to. Also we don't need to support user apps now, just make it correctly abstracted for such capabilities to come later seamlessly."
  read_as: 'the lander does not run on Node B. A landing''s checks move to GitHub Actions as compute (the owner''s plan of 2026-11-27, recorded in the docs transform), with the agents guest or the Mac used meanwhile at the lead''s judgment. The service kind is built for the platform''s own services only, with its owner field and accounting shaped so a person''s paid app can be added without changing the kind.'
- on: 2026-12-01
  decision: the backup on the drive
  said: "The backup isn't incremental??? Hmm, can we fix that?"
  read_as: 'a correction owed by the lead, not a change: the nightly backup is incremental (a deduplicated repository of 160 GiB in all; a night adds what changed). The copy of 2026-11-24 on the drive is a one-time plain copy and is not. The drive is to hold a copy of the repository itself, refreshed incrementally.'
- on: 2026-12-01
  decision: N2, the third place for backups
  said: "For now, We can put backups on the external drive on the Mac. Weve already started this. We will get more servers and storage later."
  read_as: 'the third place for now is the external drive ChoirArchive on the lead''s Mac; nothing is rented. Seen the same day: the drive holds one copy of Node B taken 2026-11-24 (184 GiB), has 210 GiB free and is not encrypted. How a nightly copy reaches a drive on a Mac that is not always on is I2''s design.'
- on: 2026-12-01
  decision: N1, Mike's stack on Node A
  said: "We can temporarily turn Mike off; downtime is worth accelerating the cutover. [...] Yes, we may stop the runner and builder VMs on node a. We can stop anything on node a to accelerate the cutover."
  read_as: 'Mike''s staging stack, the runner guest and the builder may be stopped. Stopped, not deleted: no disk or state of any guest is removed. The agents guest is where landings run today, so it is stopped only once landings run somewhere else.'
- on: 2026-12-01
  decision: N4, the account workstations
  said: "The workstations on Mike should be maintained and migrated over. They do have somewhat valuable data. Important to show continuity as proof of successful migration."
  read_as: 'ws-03, ws-04 and ws-owner are kept, backed up off the host before anything on Node A changes, and migrated into the new arrangement; the migration''s acceptance includes each workstation''s data being present and the same afterwards.'
- on: 2026-12-01
  decision: N5, what Node A as Choir infrastructure means
  said: "We do want to have computers moving between hosts, but this isn't the immediate priority. We just need to think about codesign for that, and for desktop (macOS, windows, Linux) hosts. Again, not immediately important but should design for future proof. And remember it won't take months at agentic speed to engineer this."
  read_as: 'an independent host now. The service kind and Node A''s host work are designed so that a host record, a writer lease and state that moves can be added without redoing them, and so that a desktop (macOS, Windows, Linux) can be a host; the design says where each of those would attach. The lead''s estimate of months for the second-host work is withdrawn.'
- on: 2026-11-28
  decision: order
  said: "I'm looking to get the infrastructure changes (eg node a as choir infra; mike and builder/lander as a vm) happening after exact, before we return into fixes and feature for autoradio"
  read_as: 'this mission follows the move to Exact and precedes the 1.1 row "the app made nice"; the stations that need no owner decision and touch no phone code (I0, I1, I4) may start while Exact waits on the owner''s decisions'
- on: 2026-11-27
  decision: service VMs
  said: "we should upgrade the platform so that in addition to running choir VMs, we can run arbitrary VMs inside the choir platform, including builder and lander, or utilities like podcast transcription or whatever."
now:
  status: working
  slice: 'authored 2026-11-28 from a reading of both repositories; nothing is built. I0 has had a first read-only pass on both hosts. I1 (the restore drill) and I4 (the design of the service kind) need no decision and are next.'
  source_ref: origin/main 94407bbc7
  deploy_identity: staging on 7108e9194
  candidate:
    id: none
    state: none
    ref: none
    base: none
    digest: none
    scope: []
  conjecture:
    id: IN-C1
    calibration_claim: 20261128T1619Z-the-off-host-backup-restores-today
    claim: 'the off-host backup restores as it stands, so the order here holds: prove it, add a third place, then change Node A'
    test: station I1, a restore of the newest snapshot into scratch space with both databases loaded
    edge: missing_oracle
    delta_o: 'the drill as a script that reruns, so the answer is a run and not a document''s claim'
    scope_if_supported: the backup of Node B only; nothing about Mike's data or Node A's own state
    status: active
    evidence_refs: []
  decision:
    what: backups are proved and doubled before the machine that holds them changes role; the service kind is proved with the lander before Mike
    kind: operational
    status: proposed
    evidence_ref: docs/big-picture.md, item 5
    owner_ratification_ref: none
  belief:
    believed_state: 'Node A is a hand-made machine declared in another project''s public repository, partly from a branch on one Mac, and it is the only backup target and the only place landings test. The platform has no notion of a host or of a VM that is not a computer.'
    main_uncertainty: 'whether last night''s backup would restore (it ran and the prune works, seen on the hosts 2026-11-28; no restore has been tried since 2026-10-20)'
    next_observation: station I0, read-only on both hosts
  blocker_or_risk: 'If the restore fails, the first work is repairing the backup, and nothing about Node A changes until it passes. If the false claim is true the other way (the unpushed branch is not what is deployed), I3 starts from the host and not from either branch.'
  next_action: 'the owner reads the service VM design (I4) and answers its four questions; meanwhile I0''s remaining facts and I1''s restore drill; the owner: N2 (the third place) and N1, N3, N5'
receipts: []
---

# Infrastructure after Exact

Node A becomes a Choir host. The platform learns to run a long-running VM
that is not a person's computer. The builder, the lander and Mike become
its first tenants.

Run it with `/goal docs/definitions/choir-infrastructure-after-exact-2026-11-28.md`.

The owner put this after the move to Exact and before Autoradio's fixes and
features (2026-11-28). It is drafted, not yet reviewed: no red station
starts until it is. What it starts from was read from files, not from the
hosts, and is in
[the facts file](../evidence/infrastructure-start-facts-2026-11-28.md).

## The order, and why

1. **Look.** Nobody has checked what Node A runs against what is declared.
   Part of its config is on a branch that exists on one Mac.
2. **Prove the backup, then double it.** Node A is the only place Node B's
   backup goes. The last restore drill is older than the database it would
   restore. Nothing about Node A changes until a restore has passed and a
   third place holds a copy.
3. **Bring Node A's config home.** It is in a public repository that belongs
   to another product.
4. **Design the service kind, then build it small.** vmctl knows one kind of
   VM and requires a person behind it. The smallest real tenant is the
   landing suites: no secrets, no state worth keeping.
5. **Node A runs vmctl**, as a second host that shares nothing with the
   first.
6. **The builder, then Mike.**

Stations I0, I1 and I4 depend on no decision and no other station.

## What this is not

It is not failover. Nothing moves between hosts here. A host record, a
writer lease and state that moves are the second-host mission, and that
design should start beside this one because it is the longest.
