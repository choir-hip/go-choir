# Choir Architecture Redefinition: Global-Scale Composable RLM Network

Standing: governing | kind: decided | settled-by: owner ratification 2026-12-31 after Astra + DeepSeek + Neon two-round consensus
**Status:** Converged two-round consensus (**Astra `gpt-6.3-astra` high** + **DeepSeek `v4.1-flash`** + **Neon** synthesis), updated with owner refinement (2026-12-31: *no first-class "swarm" primitive—RLM methods compose arbitrarily*).
**Codebase anchor:** `origin/main` at `6bf7221b63` (`66c7c1370c` Exact Front Program + `6bf7221b63` N1 Working Three-Casts).

> **One-sentence architecture:** *A desk is a persistent, accountable RLM that writes, versions, and executes its own methods on Exact Textures; pure Exact methods run deterministically at wire speed (zero tokens), while effectful RLM methods compose arbitrarily—sequentially, concurrently, or recursively across other RLM methods, System 1 and other models, durable self-wakes, and other persistent desks—all governed uniformly by caller-attenuated capabilities, single-writer custody, monotonic taint, Autocapital allocation, and an immutable tape.*

---

## Panel Provenance

Two-round independent architecture panel (Astra `gpt-6.3-astra` high, DeepSeek `v4.1-flash`, and Neon synthesis), ratified by the owner on 2026-12-31 with the refinement that there is no first-class "swarm" primitive—RLM methods compose arbitrarily.

---

## 1. Diagnosis: What Is Structurally Wrong Today

Both architects independently found the exact same root inversion in the live codebase: **host Go is currently the semantic switchboard, and each RLM is treated as a lone single-agent callback plugged into one step of a hardcoded Go workflow.**

### The Structural Inversion

| Current Mechanism | Code Location | Structural Defect |
| --- | --- | --- |
| Static desk registry | [manifest.go](../../internal/deskmanifest/manifest.go) | Compiled finite desk/instance table (`per_owner`, `subject`, `assignment`); one inbox/agent per document conflicts with doctrine (*a desk cares for many Textures; a Texture does not need a dedicated agent*). |
| Hardcoded routing switch | [address_resolver.go](../../internal/agentcore/address_resolver.go) | Hand-written conditionals for Capture, Beat/Front host inboxes, and subbeat Research peer exceptions; addresses single-host strings instead of node identities. |
| Host-owned Capture brain | [capture_router.go](../../internal/agentcore/capture_router.go) | Per-owner/computer mutex serializes routing; Go computes posterior decisions and dispatches open/feed/research side effects. |
| Host-owned Subbeat Research loop | [research_subbeat.go](../../internal/agentcore/research_subbeat.go) | One open round per subbeat, 168h local scans, host-constructed assignments, sequential host-inbox drain, and host-executed story open/feed. |
| Host-owned editorial machine | [newsroom_live.go](../../internal/agentcore/newsroom_live.go) | Go assigns publications, walks backwards through inbox history, interprets editorial decisions, builds documents, publishes editions, and forwards nominations. |
| Shallow, non-composable subcalls | [choir.go](../../internal/yaegikernel/choir.go), [research_children.go](../../internal/agentcore/research_children.go) | Only `choir.Research` can spawn child calls (2 hardcoded roles, max 16, 4-worker semaphore, explicitly non-recursive). No general RLM method composition or unified model-call ladder. |
| Release-owned global Exact scan | [desk_program.go](../../internal/platform/desk_program.go), [desk_ranking_inputs.go](../../internal/platform/desk_ranking_inputs.go), [desk_texture.go](../../internal/platform/desk_texture.go) | `evaluateFront` reads all placements + recent publications **twice**, spawns `choir-rank` over a release-owned binary (capped at 16 MiB), and `deskHeads` deduplicates slugs globally across owners. |
| Global scheduler & fleet scans | [dispatcher.go](../../internal/actor/dispatcher.go), [site_watch.go](../../internal/vmctl/site_watch.go) | Repeated full pending-agent scans, default 12 shared slots, `MaxWakesPerHour = 120`, and fleet-wide placement enumeration in `SiteWatcher.Tick`. |

> [!IMPORTANT]
> **The deepest scaling trap would be building one infinitely large Paper computer.** Every $O(\text{global})$ mechanism above breaks at $10^3\times$ and is physically impossible at $10^6\times$ global web scale. The cure is not tuning slots or caches—it is separating **trusted enforcement** (host kernel/broker) from **semantic organization** (arbitrarily composable desk-authored RLM methods).

---

## 2. Redefined Target Architecture

### Core Ontology: Four Orthogonal Structures

Aligned strictly with [docs/choir-doctrine.md](../../docs/choir-doctrine.md) (*Exact Texture and Autocapital*):

1. **Responsibility (Persistent Desk Node):** Stable durable identity (`Cloud`, `ComputerID`, `NodeID`, `Subject`, `Trajectory`, `TapeHead`) that continuously answers for a scope. One desk can care for thousands of Textures; a Texture never requires its own dedicated agent.
2. **Composition (Exact References, Transclusion & Method Composition):** Immutable revision-pinned references across Textures, executable methods, evidence, and rankings.
3. **Trust & Investment (Four-Stroke Learning & Autocapital):** Scoped forecast-settlement history and investment forecasts over independently settled outcomes.
4. **Authority (Capabilities, Custody, Taint):** Independently enforced by the trusted broker and custodians. **Citation, transclusion, subscription, parentage, and investment never confer permission.**

### The Keystone: Arbitrarily Composable Desk-Authored Methods

There is **no separate "swarm" concept or hardcoded map-reduce primitive** in the architecture. Instead, desks write, test, and version **RLM methods** directly inside their Exact Texture revisions, and **those methods compose arbitrarily**:
- sequentially (pipelines, verify-then-synthesize, System 1 pre-filter → frontier judgment),
- concurrently (fan-out/join over many captures, related stories, verifier ensembles, or heterogeneous model calls — patterns colloquially called "swarms"),
- recursively (a method invoking itself or other RLM methods on decomposed subproblems), and
- asynchronously across persistent desks (`choir.Wake` for self-continuation; `choir.Cast` for other persistent desks).

Every method entrypoint declares its execution tier, and **purity is verified statically from the reachable call graph and evaluator imports—never trusted from annotations alone.**

| Property | Tier P — Pure Exact Method | Tier E — Effectful RLM Method |
| --- | --- | --- |
| **Role** | Deterministic ranking, composition, filtering, rendering, and surprise/predicate detection (`0` LLM tokens) | Arbitrary composition of pure methods, model calls, concurrent/recursive RLM method invocations, self-wakes, and peer Casts |
| **Allowed Ops** | Pure computation over pinned inputs, explicit clock, and public transclusions; **no** clock/random/network/storage/model/wake | Pure methods plus authorized broker verbs only; runs inside a disposable confined activation |
| **Authority** | **Zero.** Reads only caller-supplied inputs or already-public revision content | **Caller's attenuated capability** (`caller_caps ∩ valid_leases ∩ method_declared_effects ∩ scope ∩ broker_policy`) |
| **Where It Runs** | Reader refresh, CDN/edge, offline client, replay, evaluator cache, or inside Tier E | Trusted broker activation only (never triggered by reader refresh, render, or search) |
| **Replay** | Recompute deterministically from `(methodDigest, inputDigests, clock, evaluatorVersion)` | Replay recorded receipts & adopted evidence with **zero** fresh model/network calls |

**Non-Negotiable Cross-Desk Code Rule:**
> **Authority is the caller's; provenance is the author's.**
> - **Render / transclude Desk B's Texture:** Pure dependency closure only; effectful methods **never** run on render.
> - **Desk A composes / invokes Desk B's method:** Executes under **A's attenuated capability** (never B's permissions); receipt binds A as authority and B's pinned revision as provenance.
> - **Desk A commissions Desk B via `choir.Cast`:** Executes under **B's own capability and envelope** via precommitment. `Cast` is the only way to invoke another persistent desk's authority.

### Unified Execution Primitives (REPL / Method Surface)

| Capability | Verb | Semantics & Safety Contract |
| --- | --- | --- |
| **(a) Pure Exact Eval** | `choir.Eval(methodRef, inputs)` | Evaluates pinned `texture:<id>@<rev>#<method>` with zero authority; cached by content digest; refuses any effect verb in reachable graph. |
| **(b) System 1 & Other Models** | `choir.System1(questions)` / `choir.Infer(modelClass, inputs, schema)` | `System1` routes to batched Jev (`jev_job.go` single-context batching); `Infer` routes to `cheap` / `frontier` / `on-device` / specialized models via catalog. Records provider/model ID, taint join, and real resource/shadow cost. |
| **(c) Composable RLM Method Call** | `choir.Call(methodRef, inputs, opts)` *(sync or async future/handle for arbitrary concurrent composition)* | Invokes any authorized RLM method (own or transcluded, sequential, concurrent, or recursive) inside the current activation's causal tree. Enforces strict capability attenuation, monotonic taint join, inherited deadline/envelope, zero canonical write authority, deterministic receipt ordering, and **never resumes after crash**. |
| **(d) Self-Wake** | `choir.Wake(reason, basis, precommit)` | Stages an idempotent durable continuation on the caller's own persistent inbox (no reentrant self-call; no-progress wakes refused). |
| **(e) Other Persistent RLMs** | `choir.Cast(nodeRef, objective, spec, precommit)` | Asynchronous four-stroke delegation to any local, multi-host, or federated persistent Desk Node. Runs on callee's admission/envelope; returns commitment ID immediately. |
| **(f) Subscriptions** | `choir.Subscribe(predicateRef, forecastRef, horizon, handlerRef)` | Registers a forecast-backed, indexed predictive subscription with a durable cursor; replaces hardcoded host routers. |
| **(g) Reporting & Custody** | `choir.ReportPacket(...)` / `choir.WriteV2(...)` | Closes/advances accountable obligations and stages custodian-validated canonical revisions (head CAS). |

### Ephemeral Method Composition vs. Persistent Desk Nodes

| Dimension | Ephemeral Method Composition (`choir.Call` / `Infer` / `System1`) | Persistent Desk Node (`Node` + `choir.Cast` / `choir.Wake`) |
| --- | --- | --- |
| **Lifetime** | Bound to the originating activation; dies with the activation | Survives eviction, restarts, model churn, and host moves |
| **Identity** | Runtime invocation ID in the activation's causal tree | Stable scoped `(Cloud, ComputerID, NodeID, Trajectory)` |
| **Custody & Writes** | **None** — returns typed values/proposals to caller only | Custodian-authorized fenced commits via head CAS |
| **Recovery** | **Never resumes on crash**; typed partial results + receipts | Crash closes open obligations; planned restart resumes once with durable marker |
| **Composition Patterns** | Arbitrary: pipelines, parallel fan-out/join ("swarms"), critique-revise, verifier ensembles, recursive divide-and-conquer (`O(1)` context per call) | Independent concurrent nodes connected via async precommitted Casts |
| **Cost** | Debited from caller's inherited envelope lease | Own envelope/allocation; explicit admission on callee |

---

## 3. First-Principles Reasoning & Six Resolved Design Tensions

The architectural guarantee at global web scale is testable: **unrelated world growth must not increase the work required for an ordinary local decision** (routine work is proportional to the changed neighborhood, affected subscriptions, and requested composition—with `0` LLM tokens on the Exact fast path and `O(1)` context per composed method invocation).

### D1. Promotion Rule (Responsibility vs. Computational Complexity)
- **Rule:** Keep computation as ephemeral method composition by default. Promote to a persistent Desk Node **only** when the work requires **(a) independent waiting** across crashes/deadlines, **(b) independent contactability** by other principals, or **(c) accumulated standing** (continuing Three-Cast, subscriptions, forecast/trust track record).
- *Counterexample resolved:* Fanning out 10,000 concurrent method/model calls does **not** create 10,000 persistent nodes—it stays ephemeral composition inside one activation (or one persistent orchestrator node if crash survival is required). Conversely, a single unresolved question with long-horizon forecasts justifies a persistent desk.

### D2. Single-Writer Custody vs. Globally Hot Subjects
- **Rule:** **Shard responsibility beneath a composition desk; never stripe one canonical Texture head across concurrent writers.**
- Separate **evidence arrival rate** from **canonical revision rate**: millions of observations flow into partitioned ingestion/verification/sub-claim scopes whose pure methods fold them into material changes; the story custodian serializes only canonical revisions via fenced head CAS. Within a computer, keep one semantic appender; across global scale, partition hot responsibilities across independently placed computers with their own tapes.

### D3. Composed Invocation Replay & Tiered Evidence (`K23`)
- **The Retention Test:** *Disconnect every model and delete all diagnostic traces. Can an authorized verifier reconstruct the accepted decision, identify its evidence, recompute its deterministic reduction, account for spend, and settle claims?*
- **Three retention tiers:**
  - **Tier 0 (Permanent canonical tape):** Invocation manifest (IDs, causal ancestry, pinned method/model/evaluator digests, capability subset, envelope/cost, taint labels), commitments, settlements, canonical writes, ordered adoption manifest, and consumed nondeterministic result digests/recoverable bodies.
  - **Tier 1 (Warm durable):** Per-invocation receipts and typed reports while referenced by unsettled commitments, open challenges, or live composition (cold-tierable via `K23`).
  - **Tier 2 (Evictable diagnostics):** Raw transcripts, unconsumed speculative drafts, interpreter internals, and timing spans.

### D4. Hierarchical Exact Ranking & Anti-Blind-Spot Guarantee
- **Associative mergeable summary `S = (T, τ, B, D)`:**
  - `T`: Top-$k$ materialized candidates with exact scores, revision pins, independent-origin counts, and tie blocks; `τ`: cutoff score.
  - `B`: Certified upper bound on every omitted candidate in the shard (with continuation handle).
  - `D`: Discovery/omission signals (surprises, dissent, sparse high-impact candidates, withdrawals/corrections).
- **Exact hierarchical merge:** Parent merges children's `T`; if any child has `B >= τ` (or within tie band), parent demands deeper pages **only from children that can beat `τ`**. Arbitrary non-decomposable programs must disclose incompleteness or expand scope.
- **Anti-blind-spot omission channel:** Every desk exposes a revision-addressable eligible universe, sparse high-impact dissent, and reproducible sample of excluded work so higher desks can audit/commission outside local top-$k$ without injecting artificial ranking bonuses.

### D5. Termination Without Arbitrary Limits (Including Zero-Price Local Models)
- **Autocapital allocates compute; structural invariants terminate execution.** Even free/on-device models consume time, memory, and energy.
- Every composed call carries:
  1. **Immutable causal identity** (idempotent retries/deliveries);
  2. **Finite inherited deadline** (callees can only shrink remaining deadline);
  3. **Real physical resource admission + shadow pricing** for zero-price local models (CPU/GPU/RAM/queue occupancy debited from caller's envelope);
  4. **Cycle & no-progress refusal** (repeated unresolved objective over unchanged input/method/basis joins existing work or refuses; recursive decomposition must advance a declared measure or add evidence);
  5. **Revocation/epoch fencing** and **explicit renewal** (each activation terminates; persistent responsibility continues only on new admissible triggers).
- **Zero invented rate buckets, depth caps, or hardcoded 12-slot ceilings:** only owner budgets, real physical admission, provider-observed refusal backoff, deadlines, and correctness refusals.

### D6. Exploration & Non-Incumbent Protection Under Autocapital
- **Measure from R1; enable consequential Autocapital allocation only after paired proof (R6).**
- Score producers and investors separately against independent outcomes; scope trust by subject/horizon/method revision (never a fungible global score or currency); forbid self-dealing and count correlated shared evidence once; fund newcomer/high-uncertainty exploration through an explicit, versioned, auditable exploration reserve/policy rather than letting incumbents starve discovery.

---

## 4. Expected Future Validity (1 Year → Global Web Scale)

| Scale Regime | How the Architecture Runs | Explicit Falsifier |
| --- | --- | --- |
| **A. Contained Paper (1 VM today)** | Embedded local directory, subscription index, placement table, and local broker over existing SQLite/tape/`corpusd`/gateway. Zero new microservices. | Same workload & editorial quality uses more RAM, model calls, or tape writes without cutting latency or improving accountability. |
| **B. Multi-Host Fleet (Node A + Node B + Desktops)** | `ComputerID` stays independent of physical placement; site-partitioned directories & placement leases route wakes; stale epochs fail closed at home tape head. | Routine progress requires synchronous access to every host, or placement movement produces duplicate accepted effects. |
| **C. Federated Autopaper (Independent Publishers + Personal Editions)** | Independent publisher clouds run their own nodes, tapes, and `front`/`health`/`tech` namespaces; exchange immutable public refs, change feeds, and async precommitted Casts. Personal editions compose authorized refs with local private overlays. | Useful composition requires importing another publisher's internal graph, leaking private reader interests, or a global world tape/lock. |
| **D. Stronger, Cheaper & On-Device Models** | Models are replaceable workers behind `System1`/`Infer` composed by desk-authored RLM methods. Stronger models author sharper methods; local on-device models execute private methods under shadow-priced admission. | Replacing a model forces rebuilding a desk's understanding from scratch because knowledge lived only in an opaque worker heap. |

### Assumptions That Could Still Break (Watch Closely)
1. **Semantic subscription matching at $10^6$ scale:** Arbitrary semantic predicates may resist $O(\log N)$ ANN/inverted recall; mitigate with coarse-to-fine structured event classes + exploration channel.
2. **Incremental Exact compilation:** Arbitrary desk-authored Exact code may resist incremental plans; require full-vs-incremental equivalence proofs and fall back cleanly to scoped evaluation.
3. **Hot canonical authorities:** A globally viral subject whose ordered canonical revision rate exceeds one head must re-partition responsibility into distinct Textures, never weaken single-writer custody.
4. **Derived-index privacy leakage:** Search, ANN, and subscription notifications must filter by access/taint at the custodian source, never only at render time.
5. **Autocapital concentration / slow settlement:** Track newcomer discovery rate, displaced work, and correlated endorsements in held-out replay before trusting learned allocation.

---

## 5. Converged Architecture Diagrams

### 5.1 Before vs. After Topology

```mermaid
flowchart LR
  subgraph BEFORE["Before: Host-Go Switchboard Around Lone Agents"]
    B_IN["Captures and publications"]
    B_CR["Go Capture Router (per-owner mutex)"]
    B_RH["research-host inbox (1 open round)"]
    B_RS["Lone Research RLM (1-level child cap)"]
    B_TX["Texture RLM"]
    B_NH["Go newsroom_live host inbox"]
    B_ED["Lone Beat and Front RLMs"]
    B_EX["Release-owned Front binary (double full scan)"]

    B_IN --> B_CR
    B_CR --> B_RH
    B_RH --> B_RS
    B_RS --> B_RH
    B_RH --> B_TX
    B_TX --> B_NH
    B_NH --> B_ED
    B_ED --> B_NH
    B_NH --> B_EX
  end

  subgraph AFTER["After: Arbitrarily Composable Desk-Authored RLM Network"]
    A_EV["Immutable evidence and revision deltas"]
    A_SUB["Sharded predictive subscription index"]
    A_NODE["Persistent Desk RLM Node (owns Texture, 3-Cast, and methods)"]
    A_PURE["Tier P: Pure Exact methods (0 tokens, wire speed)"]
    A_EFF["Tier E: Effectful RLM methods (arbitrary composition)"]
    A_COMP["Composed RLM methods (sequential, concurrent, recursive)"]
    A_MOD["System 1 (Jev) and other models"]
    A_PEER["Other persistent RLMs (local or federated Cast)"]
    A_TAPE["Fenced tape, custody, taint, and Autocapital ledger"]

    A_EV --> A_SUB
    A_SUB --> A_NODE
    A_NODE --> A_PURE
    A_NODE --> A_EFF
    A_EFF --> A_COMP
    A_EFF --> A_MOD
    A_EFF --> A_PEER
    A_COMP --> A_EFF
    A_EFF --> A_TAPE
    A_TAPE --> A_NODE
  end
```

### 5.2 Inside One Persistent RLM Node & Arbitrary Method Composition

```mermaid
flowchart TB
  subgraph AUTH["Versioned Desk State on Exact Texture"]
    WS["Persistent Desk Workspace (identity, trajectory, Three-Cast, subscriptions)"]
    PM["Tier P: Pure Exact Methods (verified pure call graph, 0 authority)"]
    PE["Tier E: Effectful RLM Methods (manifest ceiling + entrypoints)"]
  end

  READER["Reader / CDN / Offline Client / Replay"]
  EVAL["Pure Exact Evaluator + Content-Addressed Cache"]
  VIEW["Deterministic View, Ranked Summary (T, tau, B, D), or Surprise Signal"]

  SUB["Indexed Subscription Match, Cast, or Deadline"]
  ACT["Single-Writer Fenced Activation (disposable REPL / capsule)"]

  subgraph BROKER["Trusted Compute Broker"]
    GATE["Authority Gate (caller attenuated caps, custodian leases, taint join)"]
    ENV["Owner Envelope (deadline, spend, physical admission, local shadow price)"]
    AUTO["Autocapital Allocator (scoped trust, exploration reserve, anti-self-dealing)"]
    TAPE["Fenced Tape + Immutable Evidence (Tier 0 canonical, Tier 1 warm, Tier 2 cold)"]
  end

  subgraph COMP["Arbitrary Method & Model Composition"]
    S1["choir.System1 (batched Jev)"]
    MOD["choir.Infer (cheap, frontier, specialized, or on-device models)"]
    CALL["choir.Call (sync / concurrent / recursive RLM method calls, no crash resume)"]
    WAKE["choir.Wake (durable self-continuation, non-reentrant)"]
    PEER["choir.Cast (async precommitted Cast to peer or child persistent RLM)"]
  end

  CUST["Authorized Custodian (schema, evidence, head CAS, publication)"]
  SETTLE["Independent Settlement (outcome, lesson, trust update)"]

  WS --> PM
  WS --> PE
  READER -->|"render / pure eval only; effectful code never runs"| EVAL
  PM --> EVAL
  EVAL --> VIEW

  SUB --> ACT
  PE -->|"pinned method digest"| ACT
  ACT -->|"choir.Eval (0 authority)"| EVAL
  EVAL -->|"pure value + digest"| ACT

  ACT -->|"effectful verbs"| GATE
  AUTO --> ENV
  ENV --> GATE
  GATE --> S1
  GATE --> MOD
  GATE --> CALL
  GATE --> WAKE
  GATE --> PEER

  CALL -->|"arbitrary nested calls (attenuated, same envelope)"| GATE
  CALL -->|"typed values + receipts"| ACT
  S1 --> TAPE
  MOD --> TAPE
  CALL --> TAPE
  WAKE -->|"queued on own node inbox"| WS
  PEER -->|"async Report / receipt"| WS
  GATE --> TAPE

  TAPE --> CUST
  CUST --> WS
  TAPE --> SETTLE
  SETTLE --> AUTO
  SETTLE --> WS
```

### 5.3 Contained 1-VM → Multi-Host → Global Federated Scale (Same Protocol)

```mermaid
flowchart LR
  subgraph VM["Regime A: Contained 1-VM Paper Today"]
    V1["Embedded local directory, subscription index, broker, and SQLite/tape"]
  end

  subgraph PUBA["Publisher A Computer (e.g., Autopaper on Node A / B)"]
    A1["Capture & Research RLM Desks"]
    A2["Texture Custodian + Sharded Topic Desks"]
    A3["Category & Front Exact Methods"]
    A4["Publisher A Fenced Tape"]
    A1 --> A2
    A2 --> A3
    A3 --> A4
  end

  subgraph PUBB["Independent Publisher B Computer"]
    B1["Publisher B RLM Network (own front/tech/health namespace)"]
    B2["Publisher B Fenced Tape"]
    B1 --> B2
  end

  subgraph GRAPH["Autopaper Object Graph (Authorized Public Exchange)"]
    G1["Immutable Content-Addressed Revisions & Change Feeds"]
    G2["Signed Precommitted Casts, Settlements, Corrections & Revocations"]
  end

  subgraph PERS["Owner Personal Computer (Cloud VM or Local Desktop/Phone)"]
    P1["Authorized Public Subscriptions"]
    P2["Personal Edition Exact Methods (compose A + B + private overlay)"]
    P3["Private Working Three-Cast & Local On-Device Model"]
    P4["Autoradio & Personal Tape (owner_private never exported)"]
    P1 --> P2
    P3 --> P2
    P2 --> P4
  end

  VM -.->|"same interfaces embedded in one process"| A1
  A3 -->|"signed public refs"| G1
  B1 -->|"signed public refs"| G1
  A4 <-->|"async federated Casts"| G2
  B2 <-->|"async federated Casts"| G2
  G1 -->|"authorized public reads"| P1
  G2 <-->|"local admission & settlement"| P1
```

---

## 6. Converged Phased Migration & Deletion Plan (R1 → R6)

### Keep & Build Upon What Just Landed
- **`66c7c1370c` Exact Front Program:** Keep typed inputs, weighted placement semantics, stable publication IDs, exclusions, explicit clock, and evaluation receipts; evolve method ownership from release binary to desk-owned Texture revisions.
- **`6bf7221b63` N1 Independent Working Three-Casts:** Generalize from Beat/Front special cases to every persistent Desk Node.
- **`18a814ade1` Subbeat Live-Survivor Fix & `N1a` Accountable Inboxes:** Integration prerequisites; keep verified live-target checks and cursor-independent obligation accounting.
- **`K23` Cold Tiering:** Keep verified cold packs and tape-backed retention as the physical foundation for Tier 1/Tier 2 evidence.

### Ordered Minimal Vertical Slices (Replace & Delete in the Same Cutover)

| Slice | Build | Delete / Retire | Acceptance Proof |
| --- | --- | --- | --- |
| **R1 — Programmable Research Node (First Full Inversion)** | Integrate N1a accountability. Persistent node workspace & pinned method heads; unified broker verbs (`choir.Eval`, `choir.System1`/`Infer`, `choir.Call` with sync/concurrent/recursive composition, `choir.Wake`, `choir.Cast`); attenuated capability, taint join, envelope/receipts, and crash-never-resume; first desk-authored subbeat investigation method. Start metering all operations. | `research_children.go` 1-level prohibition & 4-worker cap; `research_subbeat.go` host assignment/orchestration, 1-open-round lock, and host open/feed applier; `research-host:*` special cases in `address_resolver.go`. *(Keep live-target, citation, custody & public-capture validators.)* | Staging drill on `d@e`: concurrent host + peer questions answered in opposite reply orders; desk composes concurrent & recursive RLM method/model calls, revises its method, handles merged/invalid targets, blocks private-to-web egress, survives cold worker replacement, closes cleanly on crash, and replays identically with models disconnected. |
| **R2 — Programmable Capture & Predictive Subscriptions** | Indexed forecast predicates (`choir.Subscribe`), incremental evidence deltas, coalesced shared investigation identities, independent ready queues, and Capture-desk-authored routing methods. | Semantic decision tree and computer-wide mutex in [capture_router.go](../../internal/agentcore/capture_router.go); hardcoded subbeat assignment policy; `dispatcher.go` global pending scans & fixed slot bottleneck where replaced by physical admission. | Replay triplicate-story & concurrent-arrival corpus: two desks share one investigation, preserve contrary sources, show one justified wake + one deferral; adding $100\times$ unrelated desks leaves examined matching records constant. |
| **R3 — Desk-Authored Exact Editorial Network** | Editable Pure Exact + Effectful method revisions for Story, Beat, and Front Textures; content-addressed evaluator cache; associative hierarchical `(T, τ, B, D)` ranking; separate anti-blind-spot omission channel; caller-authority transclusion check. | Host editorial routing/forwarding in [newsroom_live.go](../../internal/agentcore/newsroom_live.go); reverse history scans in [editor_document.go](../../internal/agentcore/editor_document.go); release-owned ranking & double full-input scans in [desk_program.go](../../internal/platform/desk_program.go). | Desk edits ranking logic without deploying Go; incremental hierarchical ranking matches centralized oracle under duplicates, corrections, withdrawals, expiry, and shuffled arrivals; sparse high-impact story reaches Front via omission channel; transcluding another desk's effectful Texture runs zero effects on render. |
| **R4 — Dynamic Organization & Hot-Subject Sharding** | General responsibility registration, partitioned subject scopes beneath composition desks, indexed discovery, and fenced split/merge handover. | Hardcoded role-pair routing in [address_resolver.go](../../internal/agentcore/address_resolver.go); bespoke Beat-only registration; global slug uniqueness in [desk_texture.go](../../internal/platform/desk_texture.go). | Partition a hot subject under live arrival stream; split and merge mid-delivery; canonical outcomes match serial reference with zero duplicate adoption, zero stale-writer commits, and constant unrelated-subject work. |
| **R5 — Multi-Host Placement & Federation** | Placement-independent node addressing, site-partitioned observation, cross-computer async precommitted Casts, publisher-namespaced desks, and independent local admission/revocation. | Single-Paper-computer assumptions; global owner enumeration on publisher reads; fleet-wide polling in [site_watch.go](../../internal/vmctl/site_watch.go). | Move live node between Node A and Node B with stale-epoch refusal; two independent publishers with identical `front`/`tech` slugs compose into a private personal edition with zero cross-owner leakage, surviving partitions and revocations. |
| **R6 — Consequential Autocapital Allocation** | Evaluate allocation programs over receipts accumulated since R1; enable owner-authorized trust-weighted investment, exploration reserve, shadow-priced local compute, and anti-self-dealing enforcement. | Static editorial priority heuristics and implicit role-topology compute allocation. | Frozen paired replay + prospective independent settlement testing newcomers, collusion, delayed outcomes, zero-price local models, and incumbent saturation against baseline on calibrated useful outcomes per unit of real resource. |

---

## Ratification

Ratified by the owner on 2026-12-31. Execution proceeds via slices **R1 → R6** (starting with R1a composable RLM method/model broker kernel and R1b desk-authored Research method), replacing and deleting each legacy host-Go switchboard path in the same cutover.
