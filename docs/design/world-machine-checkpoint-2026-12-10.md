# The world machine: where it stands (checkpoint, 2026-12-10)

Standing: undecided | kind: wanted | settled-by: nothing; a checkpoint of a design in progress, not ratified | note: section 2 is measured fact at origin/main 1735d16a6; sections 3 and 4 are a working frame

This is the whole current state of one idea, written to be read straight
through. It is rewritten whole when it changes. It gathers the owner's
statements of 2026-12-09 and 2026-12-10, a read of the code at `origin/main`
1735d16a6, and two measurements made that night. Nothing in sections 3 and 4
is built unless [current-architecture.md](../current-architecture.md) says so.
The theory it extends is [learning-engine.md](../learning-engine.md), which
governs until the owner ratifies a change.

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
two weeks, which cannot separate a desk from a base rate.

## 4. Point B: the target, and the seams left open

- Forecasts, world events and Texture claims bind to shared entities and an
  explicit span, so a forecast on one computer can be met by an event seen
  on another. Matching is per source, not per event (see 5).
- The Choir desk reads Choir as software and the Methods desk reads it as a
  learner, on the same graph, so a failure the second finds is an event the
  first can trace to a subsystem.
- The smallest change found so far: handles as entity key prefixes;
  `SubjectRefs` filled at write time; writers for the capture edges;
  a one-way export of commitment records to the corpus for platform
  computers; and the acting pack carrying a verdict only for a rule
  resolver. None of it is started.
- Sealing is left out. The seam is kept by holding the envelope (author,
  subjects, span) apart from the claim, so a sealed claim can still act as
  a subscription.
- Reflexivity is left out. A warning that is acted on reads as a miss. No
  mechanical answer is known.
- Open: whether lessons and trust move independently or trust is made of
  lessons; how the carry and the exercise of a forecast are mixed (the owner
  allows it to be learned); what a user shares and what stays on their own
  computer. [learning-engine.md](../learning-engine.md) still says a desk
  never scores itself, which this frame does not.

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
- Lane runs are unmeasured. Before the next test is designed: how many lane
  first runs there are in the window, how often they fail, which jobs fail,
  and whether the failing job is named in the gates table the lane could
  have run.
- A model check of an earlier draft found two faults that this frame still
  carries. If an event's entities are the union of its sources' entities,
  an old source can supply the entity and a new one the date, and a
  forecast is met by nothing new. And a forecast can lapse at its horizon
  and then be met when a source that arrived in time is attached late. The
  first is why matching must be per source. The second is undecided.
- That the idea was already built four times, each time partly, was not
  visible from any document before this read. That is the strongest case
  here for a page that says what a thing is before saying how it works.
