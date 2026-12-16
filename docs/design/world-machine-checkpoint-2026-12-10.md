# The world machine: measurements and point-A checkpoint (2026-12-10)

Standing: undecided | kind: wanted | settled-by: owner ratification of docs/design/world-machine-spec-2026-12-10.md; sections 2 and 3.3 are measured fact at origin/main 1735d16a6 and 6bb6e36c4

This document records the measured baseline of the codebase (Point A) and the
empirical probes (steps 0 and 1; step 2 lane-CI probe landed separately) that
ground the world-machine redesign. On 2026-12-16 the full set of owner rulings
(R1–R100), the consolidated architecture and four-stroke machine spec, and the
TLA+ verification run were imported into the repository so nothing sits outside
version control:

- Governing theory (rectified 2026-12-16): [learning-engine.md](../learning-engine.md)
- Verbatim owner rulings (R1–R100): [owner-rulings-2026-12-09.md](owner-rulings-2026-12-09.md)
- Unified architecture & abstract machine spec: [world-machine-spec-2026-12-10.md](world-machine-spec-2026-12-10.md)
- Formal TLA+ verification & findings: [four-stroke-tla-verification-2026-12-10.md](../evidence/four-stroke-tla-verification-2026-12-10.md)
- Choir self-citation baseline (M34): [choir-self-citation-baseline-2026-12-09.md](../evidence/choir-self-citation-baseline-2026-12-09.md)

Nothing in sections 3 and 4 is built unless [current-architecture.md](../current-architecture.md) says so.

## 1. Why

The purpose, in the owner's words, is "to elevate the discourse". People and
agents cannot build on each other's words until they share a reality and a
hierarchy of meaning. The world machine is a way to reach both without anyone
having to win an argument, because the referee is the world.

The owner names three levels of using AI: question and answer, task
delegation, and systems that learn. "The key to continuous learning is the
learning, not the continuous." A coding harness with a fixed prompt and a
compacted context is the second level. Choir is meant to be the third: "you're
principally learning from real-world feedback. And you can leverage that to
learn from internal experience."

World machine is the owner's name for the protocol: the four-stroke learning
engine, used by every desk, user and application. Autopaper is the first
thing built on it. Autoradio consumes Autopaper. Both run on the automatic
computer.

## 2. Point A: what is verified

### 2.1 Four things built separately

The same idea exists four times in the code, and nothing joins them.

| What | Type | Where it lives | What it is bound to |
|---|---|---|---|
| Forecasts | `types.CommitmentRecord`, `internal/types/commitment.go` | each computer's store (`choir.commitment_record`, `internal/objectgraph/registry.go`) | its parent record by id |
| World events | `store.WorldEvent`, `store.EventMembership`, `internal/store/world_event.go` | each computer's store | captures, each with a probability |
| Entities | `platform.entityRow`, `internal/platform/publication_story_entities.go` | the shared corpus (`choir.entity`) | published stories only |
| Textures | `types.Document`, `types.Revision`, `internal/types/texture.go` | each computer; published versions in the corpus | a parent revision; citations by `types.Ref` |

- A forecast names no entity and no span. `SubjectRefs`, `EmitterKind` and
  `ComputerID` are reserved on the record for records scored across
  computers, and are unused. A rule precommit has a deadline
  (`PrecommitRule.Since` and `WithinMinutes`, `internal/types/commitment_rules.go`).
- A world event has no entities. Entity types are a closed list of six:
  person, organization, place, product, work, law
  (`internal/types/story_entity.go`).
- The ready list reads `mentions_entity` and `in_event` edges that start at a
  capture (`internal/platform/capture_ready.go`). The one write of
  `mentions_entity` found starts at a publication. No write of `in_event` was
  found.
- A Texture revision holds the whole text, so a Texture already shows the
  whole current version. `types.Ref` is one reference shape for citing a
  block of a Texture or a capture, and `platform.PublicationTransclusion`
  exists. Measured use of Autopaper citing its own stories is zero.
- Mechanical settlement exists only for engineering. Every
  `PrecommitRuleKind` is about an engineering assignment: tests pass, freeze
  within a time, paths confined, verify passes, completes. The engineering
  desk is already the first tenant.
- The boundary between acting and supervising is a type. `ActingPackItem`
  has no score fields; `SupervisionPackItem` is that plus scores
  (`internal/types/commitment_views.go`). One leak: the acting pack carries
  the discrepancy class even when a model, not a rule, resolved the record.
- `internal/calibration` lets any agent write claims and settlements as
  commitment records through `/api/precommit/`.

### 2.2 The hand-written claims (step 0)

`scripts/claims_methods_step0.py`, run at 6bb6e36c4 over
[docs/calibration/claims](../calibration/claims/README.md). Each claim below
was entered on main before its number was computed.

- 107 claims are settled true or false: 60 true, 47 false.
- The stated probabilities score 0.2212 (mean Brier). A running base rate of
  the same kind, using only claims settled before each claim was recorded,
  scores 0.2546. The difference is 0.0334 (paired bootstrap 95% interval
  0.009 to 0.057). The forecasts have a small real skill.
- The later 54 claims score 0.2290 and the first 53 score 0.2133. The
  contract's rule to read the scorecard before stating confidence has not
  improved the forecasts.

The 47 misses, sorted by what failed. This sorting is one reader's judgment
of each evidence line, not a count a script made.

| What failed | Misses |
|---|---|
| The change tripped a gate that watches a list or file | 12 |
| Behaviour on the hosts: moves, drills, a controller, the relay | 12 |
| A gate or the lander was wrong, or main carried the fault | 7 |
| The operator's machine: load, a missing variable | 6 |
| The proof or measurement was wrong or could not be run | 5 |
| A flaky test the change did not touch | 4 |
| A host resource at deploy | 1 |

In 17 of the 29 landing misses the change's own content was not what
failed. A commit and its paths bear on about 12 of the 47.

### 2.3 Main's CI (step 1)

`scripts/choir_desk_step1.py --until 2026-12-10T01:10:23Z`, 14 days.

- 808 commits on main; 420 pushes with a result, carrying 782 of them. 33
  pushes failed on the first attempt (7.9%). Of 124 pushes that change code,
  14 failed (11.3%).
- A running base rate scores 0.0753. Conditioned on mutation class it scores
  0.0775, on package 0.0944, on both 0.1000. Class and package make the
  forecast worse.
- Conditioned on the previous push's result it scores 0.0469. After a
  success 11 of 386 pushes fail; after a failure 22 of 33 do. Main breaks
  and stays broken while pushes land on top.
- So there were 11 new breaks in 14 days, 7 on pushes that change code.
- 14 commits (1.7%) were cited by a later fix or revert within 72 hours.

### 2.4 Lane CI (step 2)

`scripts/choir_desk_step2_lanes.py --until 2026-12-10T01:10:23Z`, 14 days,
claims `20261210T0549Z-lane-*` entered at 51a4fd711 before the run. Lane CI
began on 2026-12-01, so there is no lead-in: every lane is new. `lane/*` push
runs only; 27 `land-verify/*` runs (8 failed) are left out.

- 509 lane runs on 178 lanes; 361 finished success or failure on the first
  attempt and 148 were cancelled. 133 lanes have a scored first run; 176 lanes
  have a scored run, and the first scored run of those failed 96 times (54.5%).
- 74 of 133 first runs failed (55.6%); 203 of 361 runs (56.2%); 179 of 283
  code-changing runs (63.3%) and 24 of 78 that change no code. Main was 7.9%.
  By mutation class: green 15 of 49, yellow 30 of 52, orange 18 of 34, red 140
  of 225. Claims: first runs at least 20% failed (p 0.7), true; at least half
  of failed runs have a local gate or test failure (p 0.75), true at 193 of
  203 (95.1%); same-lane previous run beats the base rate (p 0.75), true.
- Brier, all 361 runs: unconditioned 0.2497; class 0.2443; package 0.2412;
  path class 0.2410; class and package 0.2491; previous run on the same lane
  0.2439. On the 133 first runs: 0.2548, class 0.2289, package 0.2229, path
  class 0.2203. Unlike main, every conditioning helps a little; at a 56% rate
  the ceiling is low. After a failure on the same lane 90 of 136 fail; after a
  success 17 of 49. A running rate by job over (push, job) pairs scores
  0.0525 against 0.0659, and 0.0491 given that job's previous result.
- Failed root jobs: G (a job whose check is a `run` line of scripts/gates) 277,
  T (local go or bun test, build) 70, I (infrastructure) 96, C 12, unknown 2.
  193 of 203 failed runs have a G or T failure; 178 have only those; 6 failed
  only on infrastructure and 4 only on CI-only jobs. Landing Gates failed in
  108 of 245 runs, Vocabulary Gates 97 of 315, Nix Evaluation Gates 63 of 202,
  the non-runtime Go test shards 68 job failures, Plan CI Lanes 12 of 361.
- The infrastructure failures are 11 runs, all from 12-09 15:19 to 12-10
  00:17, at the PostgreSQL install step. The job labels read `ubuntu-24.04`
  (90) and `ubuntu-latest` (6), not the `ubuntu-26.04` the problem record
  names; not resolved.
- Handles the gate logs name (read after the claims settled, no claim depends
  on them): `check-guest-security-epoch` is in 89 of 203 failed runs (43.8%;
  35 of 74 first runs) and is the only gate in 64. The one log read shows it
  refusing a commit that lacks `Security-Effect` trailers before review, so it
  fails on a fact of review state and path, which a lane that ran
  `scripts/gates` would have seen. Then the CI classifier tests (11 runs, and
  12 Plan CI Lanes failures at the same test), `check-doc-standing` 9, the
  broker fuzz 7, the test hang guard 6, and nix eval tests (23 gate lines). Go test
  failures name 55 tests in 24 packages (`internal/proxy` 19 job failures,
  `internal/vmctl` 15); 27 distinct gate or job handles in all, 24 on first
  runs.

What the lane misses force. Of the proposed handles in 3.3, the stream names
`gate:` (a script of scripts/gates, one line of one job), `job:` and its step,
`path-class:` (the guest-security paths, and a manifest the gate watches),
`test:` and package for the Go shards, and `runner:` only for a run of
infrastructure steps that lasted nine hours. It does not need `host:`.
The stream is rich enough: 74 first-run failures and 129 later ones, against
7 new code breaks on main. But 64 failed runs are one gate that is a function
of path and review state, so a desk forecasting them would be right by a
lookup; the open question is the other 139, where the signal is the package
(0.2229 against 0.2548 on first runs).

Approximations: a lane's push is read from git, and 88 of 361 scored runs
(head already on main at the run's time) use the head commit alone, and 100
after a rebase span the lane since main; the category table and the infra test
(a step name) are hand-written in the script; "could have run" is not "did
run"; the log read of Go tests (json events) and the gate handles were added
after the first run. The 148 cancelled runs are not scored.

## 3. The learning space between

### 3.1 One primitive

What follows is the working frame. The owner's words are quoted; the rest
is a reading of them.

There are entities, and an event joins entities over a span of time: "we
should think of event as a hyper edge between nodes, which are entities or
actors." An event can be any size, and nothing leaves it; a party may be
joined only by allegation. Everything that arrives from the world is an
event, and "count every source. thats why trust is learned." The three
tenses are past, nowcast and forecast.

A forecast is an event. It is never withdrawn; a change of mind is a new
forecast that supersedes the old, and the old one is still answered. It
stakes its author's trust in proportion to what the author holds.
"Forecasts as subscriptions trigger wakes": a forecast says what its author
wants to hear about, and a forecast of a count is answered mechanically, so
leaving its range is the wake. Whether to wake is a probability, learned
and aware of cost. What is not subscribed to is attached and stacks until
asked for.

Trust is the parameters of a relationship between two entities.
"Reputation is trust from the perspective of the choir corpus": the corpus
is an entity, its forecast is everyone's forecasts weighted by its trust,
and its own record against the world is the one measure of whether Choir is
improving. An act is worth the improvement in forecasts it causes.

A lesson is an abstraction over events that changes its author's context.
It may be a forecast about the author's own results, which keeps it
answerable.

A beat is this loop pointed at a subject: a region, a podcast, a code
repository. The Methods desk is a beat whose sources are other desks'
records, set apart by what it may read and not by what it is. A Texture is
the reduction of a beat's events: "Textures always show the accumulated,
reduced current version, not a change log, not a diff, not an update."

### 3.2 What is stored and what is computed

Stored once, at write time, and never changed: who said it, which entities
it joins, over what span, what it stands on, and what it expects. What an
author was conditioning on cannot be recovered later. Visibility is also a
write-time fact.

Computed, and recomputable when the method changes: status, score, blame,
trust, and the Texture itself. A finding from a reduction returns to the
tape as a new event, never as an edit to an old record.

### 3.3 What the measurements forced

The proposed handles were repository, commit and path. The misses say the
subject of a forecast about engineering is more often one of these:

- a gate (a check script) and the manifest it watches. The predictive thing
  is a coupling: a new package and the list it must be added to, a
  dependency and its pinned hash.
- a CI job, and a test within a package. For a flaky test it is the failing
  package that matters, not the changed one.
- a host, a subsystem on it, and an operation.
- the machine that runs the gates.
- the state of main itself, which predicts the next run better than
  anything about the push.

Path helps at neither the package nor the leaf level on its own. It helps
as the path class a gate watches.

The candidate stream for the next test is a lane's first CI run and its
local gates, where most landing misses happened. Main gives seven events in
two weeks, which cannot separate a desk from a base rate; the lane stream
measured in 2.4 gives 74 first-run failures.

## 4. Point B: the target, and the seams left open

- Forecasts, world events and Texture claims bind to shared entities and an
  explicit span, so a forecast on one computer can be met by an event seen
  on another. Matching is per source, not per event (see 5).
- The Choir desk reads Choir as software and the Methods desk reads it as a
  learner, on the same graph, so a failure the second finds is an event the
  first can trace to a subsystem.
- **Process note (rectified 2026-12-16 against R57, R60, R63):** An earlier
  draft of this checkpoint listed a "smallest change" slice (entity key
  prefixes, `SubjectRefs`, capture edge writers, one-way platform export,
  rule-only acting pack verdict). That slice is recorded as a candidate
  building block, not a 48-hour trial: R57, R60, and R63 explicitly reject a
  thin slice in favour of polishing and formally verifying the full design
  first, then cutting once cleanly. Cut order is open question 7 in
  [world-machine-spec-2026-12-10.md](world-machine-spec-2026-12-10.md).
- Sealing is left out for now; the seam is kept by holding the envelope
  (author, subjects, span) apart from the claim, so a sealed claim can still
  act as a subscription (open question 5).
- Reflexivity is left out for now; a warning that is acted on reads as a miss
  without intervention tagging (open question 5).
- **Remaining open questions:** Consolidated into the eight open questions in
  [world-machine-spec-2026-12-10.md](world-machine-spec-2026-12-10.md) section
  7 and [learning-engine.md](../learning-engine.md) section 13. (The earlier
  contradiction on self-scoring in `learning-engine.md` was rectified on
  2026-12-16 to match R34–R38; desks as entities was already ruled in R74;
  learning the carry-versus-exercise mix was already approved in R97.)

## 5. What the author of this checkpoint finds unresolved

- The miss table is hand-sorted from one line of evidence per claim by the
  same agent that wrote many of the claims. A second reader would move some
  rows. The 12 that a commit and path bear on is the softest number here.
- Claim A's skill is small and its interval nearly reaches zero. 86 of the
  107 claims are landings, so this says little about any other kind.
- Claim B does not show that lessons cannot work. It shows that a rule to
  read a scorecard, with nothing that checks it was read or what changed,
  did not. The second half also had more builders running at once.
- Step 1 treats every path under `scripts/` as docs-like, takes a push's
  package as the one with the most files, and sees a fix only when a later
  commit cites the sha. The 1.7% is a floor.
- Persistence beating everything may be an artefact of how CI plans its
  jobs: a docs push reruns what the last code push broke. If so, the unit of
  outcome is a break of main, not a run, and there are 11.
- Lane runs are now measured (2.4), for the nine days lane CI has existed.
  What is left: whether a lane's author ran `scripts/gates` first is not
  read, so "a local gate could have caught it" is an upper bound; 44% of
  failures are one trailer gate, which says as much about review state as
  about the change; the infrastructure label and the runner the problem
  record names disagree.
- A model check of an earlier draft found two faults that this frame still
  carries. If an event's entities are the union of its sources' entities,
  an old source can supply the entity and a new one the date, and a
  forecast is met by nothing new. And a forecast can lapse at its horizon
  and then be met when a source that arrived in time is attached late. The
  first is why matching must be per source. The second is undecided.
- That the idea was already built four times, each time partly, was not
  visible from any document before this read. That is the strongest case
  here for a page that says what a thing is before saying how it works.
