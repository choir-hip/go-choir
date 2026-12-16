# Choir Computer Ontology

Standing: governing | kind: decided | settled-by: CLAUDE.md Product: read before changing VM, candidate, promotion, package or persistent-state behavior

**Status:** canonical architecture vocabulary
**Last updated:** 2026-10-30 (storage facts updated for the data system cutover)

This document names the durable object that Choir operates on.

Choir does not primarily give each user a autoputer. It gives each user a
persistent **computer**: a stateful private machine-world where apps, agents,
files, package installs, source trees, local builds, SQLite working state, prompts,
runtime services, user preferences, and the UI that renders that computer can
diverge from the platform baseline.

"Autoputer" remains a code/service name where the implementation currently uses
it. It should not be the product ontology. A autoputer sounds disposable. A Choir
computer is allowed to be durable, personal, divergent, useful, backed up,
forked, merged, published from, and updated over time.

## Cloud Boundary

Choir clouds are deployment and ownership boundaries. A cloud contains NixOS
host infrastructure, platform computers, user computers, source systems,
policy, and publication/subscription boundaries.

Use these terms:

- **Choir Community Cloud**: the public/shared Choir deployment, including
  `choir.news`, Autopaper (formerly the World Wire and Universal Wire), public publication
  surfaces, public user computers, and Community Cloud platform computers.
- **Private Choir Cloud**: a customer-controlled deployment with its own NixOS
  host or host cluster, platform computer(s), many user computers, private
  source systems, policy, and optional publication or subscription links to the
  Community Cloud.
- **Host**: the NixOS machine or host cluster running infrastructure services.
- **Platform computer**: a persistent computer owned by a cloud itself rather
  than an individual user.
- **User computer**: a persistent computer owned by a person or service account
  inside a cloud.
- **Capsule effect bundle**: frozen speculative effects bound to a ComputerID
  and base event head; the only self-development candidate.

Do not model a customer Private Choir Cloud as just a tenant row in the
Community Cloud. A private cloud may have a thousand employees, its own NixOS
hosts, its own platform computers, and its own private user computers.

Host-side daemons may still exist for edge routing, auth, gateway, lifecycle,
publication, or source-service work. Product authority remains scoped to the
relevant cloud and computer: platform-level semantic work belongs to a platform
computer, user-level semantic work belongs to a user computer, and speculative
self-development effects remain inside guest capsules until accepted.

## Core Object

```text
Computer =
  VM/OS/runtime state
  + SQLite app state (state.db on the computer's own disk)
  + source/build state
  + content blobs
  + artifact/provenance graph
  + route identity
```

A computer is not one database, one git checkout, one VM snapshot, or one
browser session. It is a product object composed from several ledgers with
different merge laws.

## Current Implementation Status

| Layer | Status now | Claim boundary |
| --- | --- | --- |
| Persistent user computer and VM lifecycle | **Live** | A long-lived computer is identified by stable ComputerID; a realization is replaceable machine state. Existing lifecycle/status remain projections and actuators. |
| Worker/background and candidate VM mutation | **Retired authority; canonical residue unclaimed** | Generic delegated agents are durable runs/trajectories. The rejected candidate's deletion is not canonical-main state; no current Definition authorizes cleanup or effects. |
| `internal/computerversion` constructor/verifier | **Live audited construction substrate** | `ComputerVersion = (CodeRef, ArtifactProgramRef)` is the **code/artifact identity** published at an event head — not by itself a complete restore address. Full restore completeness (event head + content witness + VM-local projection) is carried by the carrier/ontology work; do not treat the code tuple alone as "put the computer back." |
| Computer event authority | **Live effects-OFF substrate; self-development gate sequenced by the revised roadmap** | One guest appender, corpusd head CAS, embedded projection, immutable event artifacts, privacy, and recovery remain the separate semantic-event authority. The completed durable-work acceptance exercised no effects. Effects turn on through effect-specific multiagent consensus and audited actuators—not as a global ON flip and not only for reversible effects—under the Phase-3 self-development program, not a live Definition. |
| Capsules | **Implemented source candidate; effect proof pending** | Guest-local namespaces, cgroup, seccomp, Landlock, capability broker, transaction tape, and fail-closed admission require the self-development gate (revised roadmap Phase 3) and deployed acceptance. |
| Features adoption and activation | **Retired authority; canonical residue unclaimed** | AppChangePackage/AppAdoption/lineage records are not self-development authority or product fallback. Rejected-branch deletion is not a landed claim. |
| Self-development acceptance/materialization | **Gate sequenced by revised roadmap; no live Definition** | The effect-policy shape (effect-specific consensus, complete checkpointing, acceptance-fenced restore, irreversible-consequence receipts) is design evidence from the superseded `archive/choir-supervised-self-development-effects-2026-08-11.md`. Current authority is the carrier (blocked on owner decision) then precommitment records then the Phase-3 self-development program. Do not resume CTS or the historical self-dev roadmap as the schedule. |

Do not collapse a code-present substrate into a live product claim. A worker
VM, forked desktop, AppChangePackage, capsule, frozen effect bundle,
ComputerVersion checkpoint, realization, and route projection are different
objects with different authority.

## Self-Development Candidate Contract

The user experiences one stable computer identified by `ComputerID` and its
canonical event chain. A self-development candidate is a frozen,
content-addressed `CapsuleEffectBundle` bound to the computer, base event head,
trajectory, capsule identity, source tree, offline build inputs, runtime
artifacts, tests, verifier receipts, and resource receipts. It is inert until
an authorized acceptance event.

Capsules are ephemeral guest-local effect chambers. They do not own semantic
state, event ordering, acceptance, materialization, checkpoint publication, or
route projection. Candidate VMs, desktops, routes, mutable branches,
AppChangePackages, AppAdoption/lineage records, host daemons, and host repair
are not self-development candidates or fallbacks.

An implementation capsule's root is an overlay of these layers
(`docs/design/capsule-overlay-computer-state-2026-11-03.md`); every write
lands in its upper:

| Layer | Holds | Authority |
| --- | --- | --- |
| upper | the capsule's writes; `computer/state.db`, a private store copy | dies with the capsule; only the source patch and the screens leave it, through Freeze, verify and apply |
| source lower | `workspace/platform`, the computer's current source | read-only pin of the source commit; edits are the patch |
| computerLower | `computer/files`, a hardlink snapshot of the files root at one instant under the files write lock | data, not access: no credential, store handle, write path or live view (I19); writes there are scratch |
| guest root | `/`, with `/run` and `/mnt` masked | unchanged |

An accepted event changes desired state. A root-owned guest updater stages and
health-checks the immutable release before an applied event advances effective
state. `ComputerVersion = (CodeRef, ArtifactProgramRef)` is then the
**code/artifact identity** at that effective event head — not a complete restore
handle by itself. vmctl may project the checkpoint into the serving route through
its sole route-slot CAS, but the route is not computer identity or event
authority.

**Restore-set boundary (normative for the self-development gate):**
a user-computer restore addresses an event head and restores the release pointer
plus VM-local SQLite state. The shared graph database on the host (the Autopaper object graph:
captures, publications) is OUT (restoring them would rewind other computers or
shared services). Computer-surface frontend (Desktop, Texture, apps, Settings
computer panes, served asset graph) is IN by doctrine `C15`/`I25`. The
host-served SPA (`nix/node-b.nix` → `/var/www/go-choir/frontend-current`) is
current non-conformance, not an acceptable product classification as platform
control-plane software. Thin platform shell (TLS, Caddy bootstrap, `/auth/*`,
picker chrome, proxy/vmctl/corpusd, host PostgreSQL, NixOS) remains OUT. Do not claim "the whole
computer" was put back while the UI remains `frontend-current`. A successor
serving envelope is required; recording a frontend digest without that join
fails the invariant. See
[archive/memo-per-computer-frontend-2026-08-13.md](archive/memo-per-computer-frontend-2026-08-13.md).
External sends/publishes/payments are outside restore by nature.
This restore-set boundary is not an autonomy boundary. External sends,
publications, payments, and shared-ledger mutations may be autonomously
authorized by their own stronger consensus policy and actuator. They cannot be
made reversible by restoring one computer, so they require exact consequence
receipts plus compensation or a new forward action when correction is needed.
A human seat is optional unless the selected policy explicitly requires it.

The normal computer is long-lived and reconstructible. A realization may be
replaced without changing `ComputerID`; reconstruction verifies the immutable
event chain and receipts, deterministically rebuilds embedded state, and never
reruns a model, tool, or network observation.

## Store Taxonomy

(Rewritten 2026-10-30 after the data system cutover. Dolt, Store A, Store B,
the guest Dolt workspaces, projection bases, legacy pins and checkpoint JSON
are deleted. Design source:
[design/choir-data-system-frame-2026-10-30.md](design/choir-data-system-frame-2026-10-30.md).)

The host runs one PostgreSQL server with two databases that must never be
conflated:

- **Control database:** accounts, computers, sessions, key escrow, mail, and
  the host side of the tape receipts (event heads, append/idempotency,
  lifecycle, route slots). corpusd mechanically performs authenticated
  event-head and platform-control CAS here; it does not select semantic
  events.
- **Graph database:** the Autopaper object graph and shared publications
  (captures, publications, source/ingestion tables). It is separate from
  control, so a bulk graph scan cannot take the canonical log down.
- **Guest store (state.db):** one SQLite database per user computer, on the
  computer's own disk. It is a projection of the computer's tape, rebuilt by
  replay; it is never the sole durable event copy or an alternate head
  authority. The host keeps no projection bases: a guest recovers from its own
  sealed snapshots plus the tape tail.
- **The tape:** each computer's events are appended to the host (pinned, then
  compare-and-swapped, finalized only after the host's receipt verifies).
  Sealed tape segments live in the host's platform artifacts. A lost disk was
  rebuilt from the host alone on 2026-10-30 (sealed snapshot + tape tail +
  file root + escrowed key). Files sync to the host's file CAS every two
  minutes when changed.

The obsolete tag-based embedded-Dolt promotion adapter and its destructive
rollback are deleted. The guest store materializes accepted effective state;
it does not fork candidate branches, promote tags, or act as route authority.

## Ledger Split

Do not force every change through one storage abstraction.

| Ledger | Owns | Transition authority |
| --- | --- | --- |
| Canonical computer events | immutable causal envelopes, accepted/rejected effects, desired/effective heads and commitments | one guest `ComputerEventAppender` requests typed corpusd head CAS; no other writer appends semantic events |
| VM/OS/runtime | realization, installed release, running services, local caches, process environment | root guest updater and lifecycle actuators project an authorized event; realization replacement does not change ComputerID |
| SQLite app state | textures, appagent state, research `choir.Report` bodies, event index, accepted effective-state materialization (guest state.db) | deterministic reducer plus exact event-head/state preconditions; Report provenance fate-shares with append while its commitment object remains on the tape |
| Actor recovery log (narrow SQLite) | durable actor updates and compacted activation snapshots used by `internal/actorruntime` | recovery/replay only; never semantic event, trajectory, acceptance, or promotion truth |
| Choir Base (partial SQLite journal + tree/blob substrate) | append-only source/file observations, derived tree, content-addressed blobs, File Provider/materialization support | tested but not canonical computer authority; product wiring must preserve the event/guest-store boundary |
| Source/build | CodeRef source, offline recipe/toolchain/dependencies, runtime/service artifacts | capsule effect bundle becomes desired code only through an accepted event |
| Blob/content store | event bodies, encrypted/private payloads, generated media, bundles, receipts, releases, checkpoints | content-addressed pin receipts before event-head acknowledgement |
| Artifact/provenance graph | claims, citations, source anchors, verifier results, trace refs | evidence projection; cannot append, accept, or materialize an event |
| ComputerVersion checkpoint | immutable reconstruction inputs at a canonical/effective event head | published only after applied materialization or rollback |
| Route identity | serving projection of an accepted checkpoint | vmctl-only route CAS with exact accepted-event/certificate joins; never semantic promotion authority |

The filesystem is not one thing. Source files under a repo are source/build
state. Uploaded files and generated media are blob state. Runtime caches and temp
files are machine state. Documents held in the guest store may have filesystem aliases, but
the canonical semantic state belongs in the guest store (SQLite).

Therefore the rule is:

```text
Promote typed artifacts, not opaque machine accidents.
```

## Computer Lineage

Choir should track lineage explicitly:

```text
platform base P0
  -> user computer U0
      -> accepted event E1
          -> checkpoint U1
```

Platform versions, platform computers, and user computers are different levels.

- A platform version is the official Choir baseline: source, services, runtime
  invariants, default apps, default prompts, and upgrade machinery.
- A platform computer is a persistent cloud-owned computer for cloud-level
  agents, cloud-owned artifacts, publication/source systems, and shared indexes.
- A user computer is identified by stable `ComputerID` and its canonical event
  chain. Realizations and checkpoints may change without changing that identity.
- A self-development candidate is an inert `CapsuleEffectBundle` at a base event
  head, not a forked computer or serving route.
- A published package/change is a typed sharing artifact. Import/adoption does
  not accept, materialize, or route self-development.

This split is essential. Computer evolution, source sharing, and platform
deployment are different authorities and cannot substitute for one another.

## Event-Derived Change Paths

### Computer-local self-development

A local self-development operation targets one explicit `ComputerID`; it does
not target `origin/main`, a candidate VM, or an ambient current computer.

```text
canonical base event head
  -> capability-bound capsule work
  -> frozen effect bundle
  -> independent verification
  -> external scoped acceptance event
  -> root guest materialization and health
  -> applied event / effective state
  -> ComputerVersion checkpoint
  -> vmctl route projection
```

Concurrent causal observations may append while the proposal is open, but
acceptance binds the immutable proposal/bundle plus exact desired and effective
heads and commitments. A changed state projection refuses acceptance; it is not
silently merged. Rejection retains the full event history without applying the
bundle. Rollback selects a prior applied event/checkpoint and rematerializes it;
events are never deleted.

The typed state transition—not a generic filesystem merge—is the authority:

- Source/build effects are ordered in the frozen bundle and rebuilt from
  pinned offline inputs.
- Typed research `choir.Report` evidence claims fate-share their exact
  guest-store projection with the event append; the corresponding commitment
  object remains on the tape rather than in a third store.
- Blobs, private payloads, verifier results, releases, and checkpoints are
  immutable content-addressed artifacts with signed receipts.
- Runtime state is materialized by the root guest updater; opaque running
  machine state is never merged or promoted.
- vmctl changes only the serving route after verifying the accepted-event,
  materialization, checkpoint, verifier, and certificate joins.

### Platform and public change

Platform source changes still land through GitHub main, CI, NixOS deployment,
and staging acceptance. Shared apps, agents, themes, publications, and other
artifacts use their own package/publication protocols. Neither path appends a
computer's acceptance event merely by deploying or importing bytes.

## Event and Projection Receipts

Every nontrivial self-development transition produces independently verifiable
immutable evidence:

```text
computer_id
operation_id
canonical_event_head
desired_event_head
effective_event_head
desired_state_commitment
effective_state_commitment
proposal_event_ref
bundle_digest
verifier_certificate
decision_event_ref
materialization_receipt
checkpoint_receipt
route_projection_certificate
route_transition_receipt
rollback_target
```

The canonical event chain proves ordering, authority, privacy commitments, and
desired/effective transitions. Signed materialization, checkpoint, and route
receipts attest projections of that state. They cannot acknowledge the event
they project. Idempotent retries return the original durable receipt; changed
requests conflict before effects.

## Platform Updates To Divergent Computers

The hard long-term operation is not just candidate promotion. It is letting users
diverge while still receiving platform improvements.

```text
platform P0 -> P1
user     P0 -> U1

update = merge/rebase platform delta P0->P1 into user delta P0->U1
```

This requires typed platform deltas. If a platform change is only an opaque VM
snapshot, it is hard to merge into divergent user computers. If the platform
change is expressed as source/build deltas, SQLite migrations, blob/package
updates, prompt/agent package updates, and artifact schema changes, the update
can be checked ledger by ledger.

The practical rule:

```text
User computers may be opaque and personal.
Shared changes must become typed artifacts.
```

## Current To Ideal Continuum

Current state:

- audited ComputerVersion construction, verification, route CAS, rollback,
  reconstruction, and no-SSH inspection are live;
- the effects-OFF cutover provides one canonical per-computer event appender,
  private payload protocol, guest updater, public self-development API/CLI,
  and capsule-bound engineering-desk mutation; direct retired worker/candidate/
  package mutation paths are deleted or refuse;
- the capsule executor's namespace, cgroup v2, overlayfs, seccomp, Landlock,
  inherited AF_UNIX listener, reconnect, and cleanup path passes the exact
  Node A Linux proof;
- self-development activation and deployed effects remain disabled until the
  C/D/G2 gates bind the exact staging guest, kernel receipt, genesis, and
  proposal path.

Near target:

- one stable ComputerID owns a complete privacy-safe canonical event chain;
- the management desk cannot mutate directly; engineering effects are
  capsule-bound; research reports evidence through `choir.Report`; and retired
  aliases refuse;
- an inert frozen bundle becomes desired state only through scoped external
  acceptance and becomes effective only after verified guest materialization;
- checkpoints and vmctl routes are reconstructible projections with explicit
  rollback receipts.

Ideal direction:

- users can evolve Choir inside Choir without host access or candidate VMs;
- complete audit preserves learning from proposals, refusals, failures,
  rejections, applications, and rollbacks;
- cross-computer publication or divergent-platform reconciliation requires an
  authority policy for that shared surface and qualified multiagent consensus;
  it is not inferred from self-development authority, and human participation
  is policy-selected rather than universal;
- the artifact graph records who changed what, what verified, what failed, what
  was reused, and what became public memory.

## Supervision Actor Contract

- **Texture document authority has two writer classes:** `AuthorUser` owner
  edits with immediate canonical-head CAS, and `AuthorAppAgent` Texture-desk
  revisions. No other desk writes document text. Each Texture semantic-change
  turn creates one monotonic, self-contained version; no-change turns create
  none. `texture_turn_committed` lifecycle events are not revisions. The Texture
  desk's only jobs are revising the document and communicating with other desks.
- **Four persistent root RLM desks:** Texture, management, engineering, and
  research run yaegi Go cells in killable subprocesses. Management is the
  one-per-ComputerID coherence/error-correction and resource-arbitration desk,
  never a document or computer mutator or concurrency limiter. Research has
  read-only world and message authority. Engineering uses capsule-bound
  per-assignment sub-RLM cells and its effect verbs are `Complete`, `Freeze`,
  and `Verify`.
- **Management admission:** management issues delegated `choir.Cast` to admit
  one live engineering assignment per computer in the initial sequential phase.
  Requests have durable computer-scoped arrival ordinals, FIFO selection among
  non-expired requests, terminal/supersession/deadline expiry, failure rather
  than hanging deadlines, and retryable refusal with work pending. An
  assignment may hold N capability-bound capsules; the transitional
  implementation is 1:1. Later parallelism (N assignments and an admission
  ledger with overcommit) requires a release gate after sequential proof.
- **Memory containment:** `memory.high` = requested, `memory.max` =
  2×requested, `memory.events` OOM counters as feedback; no PSI pause/resume
  tier or zram dependency. Long-term, dynamic VM resize under Cloud Hypervisor
  makes admission accounting advisory.
- **Commitment supervision:** commitments are OG objects on the tape, never a
  third store. `choir.Report` resolves commitments, scores stay off the acting
  desk's context, and the ledger is management's supervision surface.

## Naming Rules

- Use **computer** for the durable product object identified by ComputerID and
  canonical event chain.
- Use **realization** for replaceable VM/OS/runtime machine state.
- Use **CapsuleEffectBundle** or **frozen effect bundle** for a speculative
  self-development candidate.
- Use **ComputerVersion checkpoint** for immutable reconstruction inputs at an
  event head.
- Use **route projection** for the currently served checkpoint; never call it
  semantic promotion authority.
- Do not use **background computer**, **candidate computer**, **worker VM**, or
  **candidate VM** for current product architecture; those forked-machine
  concepts are retired as self-development candidates.
- Use **forked computer** (owner-ratified 2026-10-01) for a new sibling
  computer constructed from a parent's checkpoint or machine snapshot. It has
  its own ComputerID, canonical event chain, and freshly minted identity
  material, and records its parent by lineage. It is never a candidate of its
  parent. Its results reach other computers only through publication and
  adoption. A fork is **ephemeral** (no route, reclaimed first, discarded by
  default) or **persistent**.
- Use **machine snapshot** for a paired memory/VM-state + disk capture of one
  realization, valid only for the same guest image and hypervisor version.
  Use **semantic snapshot** for a ComputerVersion checkpoint (event head,
  release, content witness), which is portable and the only distributable
  form.
- Use **autoputer** only for existing service/process names or legacy references.
- Use **VM** or **microVM** only for the implementation substrate.

The user should not have to care which realization serves the computer. The
implementation must bind and verify realization, event, checkpoint, and route
transitions.
