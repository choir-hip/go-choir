# The four-stroke learning engine

Standing: governing | kind: decided | settled-by: owner ratification 2026-12-16 (building on 2026-11-13/14 and 2026-12-08/09/10); named in CLAUDE.md Desks

The theory of how a Choir computer learns, and the one current home for it.
Written 2026-11-14 from the owner's statements of 2026-11-13 and 2026-11-14
(section 12), updated 2026-12-09 with code audits and graph-learning rules,
and ratified 2026-12-16 with all eight open design decisions closed in
[design/world-machine-spec-2026-12-10.md](design/world-machine-spec-2026-12-10.md).

The consolidated governing architecture and abstract machine specification is
[design/world-machine-spec-2026-12-10.md](design/world-machine-spec-2026-12-10.md).
Measured code reality and the three empirical probes (steps 0, 1, 2) are in
[design/world-machine-checkpoint-2026-12-10.md](design/world-machine-checkpoint-2026-12-10.md).
The formal TLA+ verification run is in
[evidence/four-stroke-tla-verification-2026-12-10.md](evidence/four-stroke-tla-verification-2026-12-10.md).

Sections 8 and 9 were rewritten on 2026-12-09 from a read of the code at
`4a08761de`, each line re-read in code or marked as not re-read, and
sections 14 to 17 reflect the 2026-12-16 ratified design.

**Authority.** This page is the theory. The historical 2026-11-08 practice snapshot is
[archive/precommitment-records-practice-2026-11-08.md](archive/precommitment-records-practice-2026-11-08.md).
Architecture stays normative in [choir-doctrine.md](choir-doctrine.md). This
page replaces `precommitment-records.md`, `psa-theory-2026-11-08.md`,
`design/bayesian-trust-2026-11-04.md` and
`design/tasks-precommit-icrl-2026-10-24.md` as the place to read what the
mechanism is for; those four (`precommitment-records.md`, `psa-theory-2026-11-08.md`, `bayesian-trust-2026-11-04.md`, `tasks-precommit-icrl-2026-10-24.md`) live in git history prior to the 2026-12-16 archive prune. Where this page and the code disagree,
section 9 says which is the plan and which is the fact.

## 1. The engine

**Call it. Check it. Learn it. Earn it.**

| Stroke | What happens | Code name today |
|---|---|---|
| **Forecast** | Before acting, reading, retrieving, or delegating, say what you expect, with a probability (R34). | precommitment record; `Precommit`, `Cast` with `p_success` |
| **Outcome** | What actually happened, checked by the world, host rules, external desks, and the actor's own self-score — where the **difference** between self-score and external scores is the key signal (R35–R37). | settlement, resolve, score |
| **Lesson** | Write down the abstraction that updates context and prompts to reduce misconceptions, carrying its own forecast recursively (R28, R54–R55, R75, R97). | built for Autoradio's notebook only (section 9) |
| **Trust** | Relational parameters between entities (with reputation as the Choir corpus's trust in an entity) that determine how much compression, forecast weight, or authority is granted ahead of the next outcome (R46, R72, R95). | ceiling, lease, act gate, breaker |

The strokes run in that order and a skipped stroke means the engine does not
run. One stroke makes the power: the outcome meeting the forecast. The
surprise is the fuel, and a forecast that is never met by an outcome is intake
with no spark. Trust is also the flywheel: it carries what was earned into the
next cycle.

**The core subloop and REPL bundling (R31, R32, R34, R39–R41).** Every read,
retrieval, or delegation passes through four-stroke learning: predict before
you read or retrieve, and nest the loop when delegated (beat -> story ->
research -> read), lifting next-token prediction into belief space for
in-context reinforcement learning (R34). The four strokes are bundled directly
into ordinary REPL operations rather than exposed only as bare calls — bundling
the learning protocol with ordinary agent actions is the whole point of the
REPL over bash (R39–R41). An RLM never writes generic objects to the graph;
every write goes through the four-stroke protocol (R31). Lacking the
four-stroke learning concept explicitly in code (beyond "precommitment records")
is a defect to fix (R32).

An engine cycles in order to move something. This is not a loop that returns
to where it started (owner, 2026-11-13: "You want to be making progress").

## Autocapital

Owner direction, 2026-12-29. The three factors organize what we understand.
The four strokes govern how we change that understanding and invest in it.

- **Pastcast.** How did we get here? Compress the relevant history at several
  scales, from institutions and political economy down to a single decision.
  State the interpretation, whose interests and assumptions it reflects,
  and the strongest competing account. Preserve what happened, what we
  believed then and how we now read it as separately recoverable claims.
- **Nowcast.** What matters now? Identify the change, the evidence available
  at this cutoff, the consequential omissions and what remains disputed.
- **Forecast.** What follows under each interpretation? Specify observable
  differences, probabilities, horizons and what would change our minds.

The pastcast may account for 80–90% of the material by volume. That is an
intuition to measure, never a prompt quota. Write it so a different model
can bridge roughly a year of missing context. Let it descend through exact
transclusions for finer detail. Keep earlier editions intact when later
evidence changes the interpretation. The factors can inform a short answer,
a chart or a film without appearing as three headings.

### How interpretations earn trust

Owner direction, 2026-12-29. The pastcast and nowcast help calibrate a
forecast. **The precommitted forecast is how an interpretation puts itself
to the test.** Capture, each story Texture, each beat and the front page
all predict what comes next. Each is responsible for its own judgment,
even when they share evidence.

Before acting, bind the forecast to the exact pastcast and nowcast revisions,
the evidence cutoff and the dependencies used. Record the observable claim,
probability, deadline and independent settlement rule. A revision can issue
a new forecast while the old one remains due on its original terms. A later
pastcast can explain a surprise without taking credit for predicting it.

Use forecast scores over comparable settled questions as a proxy for how
much to rely on the interpretations that produced them. Scope trust by
question and horizon. Compare against a simple baseline and preserve
misses, omissions and unresolved outcomes. A single correct prediction
cannot establish a causal explanation. When two accounts predict the same
thing, that outcome cannot distinguish them. Seek the next observation on
which they disagree. Score the combined judgment once unless separate
predictions let us distinguish the contributions of its parts.

#### One port closure at four scales

Illustrative precommitments, all made before the next bulletin.

| Responsibility | Forecast | Independent settlement |
| --- | --- | --- |
| Capture | 80% that the port authority will issue a new operating notice by noon | Check the authority’s dated archive independently of our ingest |
| Story | 70% that cargo operations will still be suspended at 18:00 | Check the operating log at that time |
| Trade beat | 55% that at least two carriers will announce diversions within 48 hours | Check distinct carrier advisories |
| Front page | 60% that the closure will have greater consequences than the competing tariff story over seven days | Blind comparison using a rubric fixed at cutoff, later evidence and both frozen candidates |

The notice can arrive, the closure persist and diversions remain rare.
Capture and the story may have read the situation well while the beat
overestimated spillovers. The front page still owes its own comparison.
A page cannot settle its forecast by choosing what to display. Keep the
question of which event mattered separate from whether the layout helped
readers understand it.

### A desk investing in another desk

Suppose Health predicts that an AI investigation will change which protein
design claims Health treats as credible. The existing precommitment record
carries the investment. The following is a proposed test of the mechanism.

1. **Forecast.** Before commissioning work, Health names the AI Texture and
   starting revision, the expected change to a specific Health judgment,
   probability, deadline, comparison, independent test, proposed compute and
   trust at stake. Record what Health would otherwise do with that capacity.
2. **Outcome.** Link the resulting revision, actual cost and subsequent
   Health decision. Check against later independent evidence. A citation,
   a revision or mutual endorsements alone cannot settle impact. Distinguish
   an unobserved outcome from a negative result.
3. **Lesson.** Revise the account of why the work did or did not help.
   Good research can arrive too late or answer the wrong question. Preserve
   separate lessons about doing the work and choosing to back it.
4. **Trust.** Update the producer's standing for this kind of work and the
   investor's standing for predicting its impact separately. A failed bet
   can cost the investor future discretion. Record how the next allocation
   differs and let that decision itself be scored.

Across computers, exchange only authorized records and readable evidence.
Each Autoputer Desk evaluates the forecast locally and remains accountable
for its own allocation. No reader's private conversation travels with a
public Texture. A forecast can influence priority without granting a lease,
moving credits or changing the owner's spending authority.

### What we have to learn

Trust is relational. How much evidence to recheck and where the next unit of
compute will help most are different decisions. Compare allocation policies
in replay before changing live behavior. Test newcomers without a track
record, a mature desk with little marginal need, costly dissent, slow outcomes
and reciprocal endorsements backed by the same source. Measure concentration,
missed discoveries and displaced work alongside calibration and useful work
per unit of compute. The stake size, settlement rule, treatment of correlated
bets and means of supporting exploration remain research questions. No fixed
quota, global reputation score or exchange rate follows from this principle.

## 2. Two rules (amended 2026-12-09, R34–R38)

**Rule 1. Self-scoring is encouraged, never sole authority; the difference
between self-scores and external scores is the key signal.**

The November 14 draft stated a flat prohibition ("The one who made the forecast
does not settle it"). On 2026-12-09 the owner explicitly softened that rule
(R35–R38) while keeping external reality as the anchor:

- **Self-scoring is encouraged (R34–R35).** A desk predicting before a read,
  retrieval, or delegation can and should score its own prediction.
- **Multi-directional external scoring sits alongside it (R29, R35, R50).**
  Downward supervisory scoring (front page scores beats; beats score stories),
  upward inverse scoring (stories score beats; beats score front page), lateral
  cross-desk scoring (desks covering the same topic score each other), and
  Texture desks scoring the capture desk against full raw sources.
- **Model abstraction (R38).** Cross-desk scoring means desks scoring each
  other, not pitting model families against one another; scores, lessons, and
  trust attach to the desk.
- **The world keeps RLMs honest (R36).** RLMs are permitted to write scores
  inside the REPL; do not over-engineer anti-gaming fences against desks
  writing scores, because the constantly changing world and incoming source
  stream keep the record honest. What remains barred is an unverified
  self-score standing alone as sole authority over trust or external grants, or
  an actor fabricating the underlying world/mechanical event itself.
- **The key signal is the difference (R37).** Rather than scoring scores in an
  infinite regress of meta-scorers, what matters is the **difference between a
  desk's self-score and external scores** on the same forecast.

**Rule 2. No hidden dossiers on humans; empirical feedback for agent desks (clarified 2026-12-16).**

- **For humans:** No hidden dossiers. All user personalization lives on the
  user's own computer in files represented as readable, intelligible, editable
  text. We do not secretly track or profile people.
- **For agent desks:** What feedback a desk sees is an empirical engineering
  question: **give a desk whatever feedback actually improves its future
  forecasts**, and test/measure what helps versus what causes rubric gaming
  (starting with world outcomes, peer/supervisory disagreements, and
  self-versus-external differences visible to the desk, while keeping
  third-party rubric audits separable when testing for judge gaming).
- **Readable is not writable.** A desk reading outcomes or differences cannot
  alter another party's score or the underlying raw world event.
- **A test may be unseen until it is marked.** A blind arm or held-out window
  stays hidden while open so evaluation stays honest.

## 3. The outcome is the teacher

Owner, 2026-11-14: "Yes, the outcome is the teacher."

The engine is pedagogy as much as machine learning. The student forecasts, the
outcome marks the paper, the student writes the lesson in their own notebook,
and trust is what the student has earned, including trust in themselves. Both
rules are what any decent classroom already does: the student does not mark
their own exam, and the student gets the marked paper back.

Outcomes differ in how well they teach. A good teacher is prompt, specific and
cannot be flattered.

| Outcome | Speed | Can it be flattered? |
|---|---|---|
| A listener's skip or listen | seconds | no |
| A test, a deploy, a rollback | minutes to days | only by gaming the test |
| The world settling a source's claim | days | no |
| A judge model with a rubric | fast | yes, by a desk that can read the rubric |

This is why the engine is built first where the teacher is best (section 8),
and why a judge model needs more care than the other three.

**The three-question test** for any place a forecast is made:

1. Is there a teacher? (Does an outcome — world arrival, host rule, or desk
   score — meet it?)
2. Is it anchored outside the author alone? (Either an external/world outcome
   settles it directly, or a self-scored read/retrieval/delegation forecast is
   paired with supervisory, inverse, cross-desk, or world scoring so the
   self-versus-external difference exists, per R35–R37.)
3. Does the student get the paper back? (Rule 2, the self-vs-external
   difference, and the lesson stroke.)

A site that fails a question is fixed or stops asking for the forecast.

## 4. Two quantities, and what trust is

A settled forecast yields two different things with two different readers.

| Quantity | Question | Read by | Used for |
|---|---|---|---|
| **Calibration** | Was the forecast honest? | the actor | its next forecast |
| **Reliability** | Did the outcome meet the requester's criteria? | the delegator | trust |

A proper score makes honesty the best policy for calibration. Reliability is
judged against criteria the requester set, so forecasting failure and then
failing earns calibration and costs reliability. Timidity does not pay.

**Trust is what you are given ahead of the outcome.** It is consent to be
exposed before the evidence is in.

- **Everything gets an outcome, always.** That does not depend on trust; it is
  the cycle. Checking is also not distrust: a second perspective finds what
  the first cannot, whoever the first is.
- **Trust decides whether the check blocks the act.** A trusted desk acts and
  is settled after. An untrusted one waits.
- **Stakes set how much trust that takes.** Small and reversible needs little.
  Irreversible needs a great deal, or stays gated for good. The impact classes
  I0 to I4 are this scale and stay in the core.
- **Calibration is what makes an actor's own uncertainty usable.** A desk
  whose 0.6 means 0.6 tells the delegator when to check first. A desk can be
  unreliable at a task and still trustworthy about how unreliable it is.
- **Trust belongs to a relation:** who, whom, for what. Inside one computer
  there is one truster, the owner, acting through management. Across the
  network, **reputation is trust from the perspective of the Choir corpus**
  (R95): the corpus is itself an entity whose trust-weighted aggregate forecast
  is scored against the world as the single top-level measure of improvement
  (R96).
- **Where trust matters most in Autopaper (R46, R59).** Corroboration remains
  a standing rule: trust never lets a desk publish off a single source. Trust
  matters most (1) toward the **capture desk**, where calibrated trust yields
  higher compression (Texture desks never stop reading raw sources, but trust
  lets them read fewer raw sources per story so stories synthesize more total
  sources), and (2) toward **forecasts**, where calibrated trust creates alpha.
- **No withdrawal; implicit reputation staking; carry and exercise (R92–R97).**
  Forecasts cost nothing to issue and are never withdrawn; changing one's mind
  issues a new superseding forecast event while the old forecast stays and is
  still answered, forming an aggregatable narrative. Each forecast implicitly
  stakes its author's reputation in proportion to reputation held. Scoring
  combines **carry** (belief held over time) with a stronger **exercise** bonus
  for holding the right call at resolution; how carry and exercise are mixed
  may be learned (R97).
- **Trust is also turned inward.** An actor's confidence is earned the same
  way: a record of having called it and been right. Owner, 2026-11-14:
  "Learning isn't just about learning, but about self-confidence."

Trust is the unexpected stroke and the most important one. Owner, 2026-11-13:
"the greatest significant bit of the meaning of language or ideas is the
relationship between the speaker and the audience. And that's a question of
trust." A lesson is a suggestion, and trust is upstream of suggestibility, so
a lesson is read according to where it came from. That is what joins the
fourth stroke back to the first.

## 5. Lessons

The lesson stroke is the one the system lacks outside Autoradio's notebook
(section 9.1), and the measured evidence says it is where the gain is
(section 9.2).

- **The student writes it.** The actor writes the lesson at the outcome, in
  its own words. The teacher marks; it does not dictate the takeaway. No text
  shown to an actor tells it which way to move a number ("be less confident").
- **A lesson cites its records.** A bare lesson loses the forecast, the
  failure and the revision that justified it. A lesson is an index over
  events, never a replacement for them.
- **A lesson is about the task, not the self.** "On schema migrations,
  estimates ran short when the table had triggers (4 of 5)" teaches. "You are
  over-confident" invites a uniform shift and loses discrimination.
- **A lesson attaches to the role and the task, and must survive a model
  swap.** Owner, 2026-11-13: "behavior is model specific but learnings are
  valuable insomuch as they generalize. Models have short lifetimes." Model
  churn is a free test: a lesson that stops holding after a swap was not a
  generalization.
- **Evidence about an actor stays keyed to the actor.** A model's calibration
  offset does not transfer to its successor. That is a record about an
  occupant, not a lesson about the work.
- **A lesson carries a forecast.** "Misses of this kind fall." It is settled
  by the records of the runs that read it, so a lesson is scored like anything
  else, and promoting one into shared context is an act under the same trust.
- **Most outcomes confirm.** The stroke always fires, but usually its result
  is that an existing lesson held again and its count goes up. New lines come
  from surprises. The notebook stays short enough to read.
- **The highest lesson is the generalization** that lets several lessons be
  deleted. Owner, 2026-11-13, on why: it restructures the whole ontology "into
  a lower energy state", so there is less updating afterwards.
- **Prompts are programs; lessons are world modeling, trust is sources (ratified 2026-12-16; R8, R28, R54–R55, R75, R97).**
  A lesson updates an RLM's initial prompt and REPL ("prompts are programs in
  a particular program space"); standing RLMs receive iterative updates while
  new stories initialize from current world understanding. **Lessons are about
  world modeling** (reducing misconceptions about how the world works); **trust
  is about sources** (and desks/actors as information channels), with natural
  crossover when media institutions or deceptive public figures themselves
  become part of the story. Both are derived as distinct, complementary
  projections over the same append-only event tape. Lessons recursively carry
  their own forecasts, and at usage scale proven symbolic lessons can distill
  into model weights (R8).

When the owner promotes a lesson by hand into [AGENTS.md](../AGENTS.md), that
is this stroke at full verification. A desk promoting a lesson into a shared
stub is the same act under a lease.

## 6. Getting the paper back

In a system that learns in context, behaviour changes only when context
changes. What reaches which model, and when, is the learning system.

| What | When | Why then |
|---|---|---|
| Lessons for the role, each with its count | always, in the prompt stub | standing context shapes the whole run |
| The record that bears on this decision | returned by the verb, at the forecast or the delegation | the question arises at the decision |
| The raw records | on demand, through the REPL | the reason to dig is a surprise, which is also when a lesson gets written |

Records are stated plainly and without spin. Accurate, no optimistic bias, no
identity labels: "you said 0.8 on these and 5 of 9 held", not "over-confident".

## 7. One cycle at every scale

| Scale | Forecast by | Teacher | The lesson is written back to |
|---|---|---|---|
| One run | the run | the tool result | the run's own context |
| A desk | the desk | a rule, a blind judge, another desk | the verb-time record |
| A role | whoever holds it | the same | the lessons in the stub |
| The computer | a mission | CI, staging, the owner | the operating contract |
| Across computers | a publisher, a source | the world, other readers | published objects and their records |

## 8. Where it is built, in order

Fastest and best teacher first. Read in code on 2026-12-09 at `4a08761de`.
Each line says whether it is built, partly built, planned or theory. Planned
work is named by its station (G1 to G10) in
[the graph mission](archive/definitions/choir-learning-trust-2026-12-08.md) (now superseded by [K9](definitions/choir-world-machine-learning-engine-2026-12-16.md)). At that
commit the mission lists every station except G7 (this page) as pending, so
nothing marked planned below is built.

1. **Autoradio.** The DJ forecasts each segment. The listener's act settles
   it. Forecast, outcome and lesson run in code. Trust does not
   ([goal](definitions/choir-autoradio-learning-loop-2026-11-18.md);
   [design](design/autoradio-learning-engine-2026-11-14.md)).
   - *Forecast, built.* Each content segment carries one `p_heard` and a
     `caused_by` (`internal/agentcore/api_autoradio_programme.go:964`, checked
     at `api_autoradio_programme_lines.go:261-272`). A podcast clip carries no
     forecast.
   - *Outcome, built.* Only the listener's end-of-segment act settles, once,
     by rule (`api_autoradio_settle.go:92-110`). An ending that a desk op
     caused writes a no-verdict notice and settles nothing. An entry the
     phone placed itself has no forecast and settles nothing (`:101`). A
     settled claim is never settled again, so a replayed skip stays as it was
     (`:134-140`). Planned fix: G8.
   - *Lesson, built.* The notebook. A new line cites at least two settled
     forecasts (`api_autoradio_notebook.go:675`). The next call is shown
     "heard h of m" for each line, read from the ledger (`:252-263`). The DJ
     retires a line by an op that cites one settled forecast (`:707`).
   - *Trust, not built.* Nothing in the radio path reads the trust view, and
     no rule retires or promotes a line. The function that turns a
     settlement into a take's outcome (`internal/calibration/autoradio_take.go:34`)
     has no caller outside tests, so a publisher's record does not fill.
     Planned: G8.
   - *On the device, nothing is forecast.* The phone shows the desk's
     forecast (`mobile/AutoradioLab/radio-model.ts:225-230`) and writes none.
   - *Not measured.* Whether the lessons help is ledger claim C120, listed
     open on 2026-11-19 (`docs/calibration/claude-ledger.md:403`); not
     re-read for a later settlement.
2. **Autopaper.** A source's dated claim is a forecast and the world settles
   it. For one reader, a story's importance is a forecast and that reader's
   listening settles it. The listener's edition is the junction between the
   two. This is theory. In code, the paper learns nothing about a source, an
   entity, a story or its own front page:
   - *No claim, no score.* The graph registers the edges `captured_from`,
     `cites_capture`, `relies_on`, `mentions_entity` and `in_event`
     (`internal/objectgraph/registry.go:289,361,370,374,378`). No node is a
     claim and no edge says who said what. No code writes `relayed_by` or
     `published_by`. The source table has no field that says a source is a
     relay (`internal/sources/registry.json`, 253 sources: 179 rss, 73
     telegram, 1 gdelt). Planned: G2, G3, G6.
   - *A capture's outlet is the domain of its address.* A capture records the
     feed it came through and the item's address (`internal/sources/types.go`,
     `Item`); its outlet is the registrable domain of that address
     (`internal/platform/capture_ready.go:128`). Nothing records "came
     through X, said by Y".
   - *The paper's importance is one model's opinion.* A host job asks a model
     for a rating from 1 to 10 against a rubric
     (`internal/frontimportance/scorer.go:626`); I found nothing that checks
     it against what happens. A score row is kept for 14 days after its story
     leaves the scored window (`:45`).
   - *The front.* Order is importance times a depth factor times a decay with
     a 24-hour half-life (`internal/frontrank/rank.go:177-190`). The
     canonical first page's renders are recorded
     (`internal/platform/front_render_record.go:163`), so its history could be
     scored. Nothing scores it. Planned: G4.
   - *No reader signal reaches the paper.* I found no code in
     `internal/platform` that reads a listener's edition or a listening act.
     (`internal/frontrank` uses "edition" for the time of a digest, which is
     another thing.) This matches decision GD5 of the mission, whose default
     is that listening stays on the person's computer.
   - *The root Texture is built and off by default*
     (`internal/store/computer_setting.go:127,190`). It predicts nothing.
     Planned: G5.
   - *The edition is a topic file on the phone.* The edition text the phone
     sends the DJ is hard-coded empty
     (`mobile/AutoradioLab/radio-bridge.ts:195`), and the server's own
     notebook wins over any edition the phone sent
     (`api_autoradio_notebook.go:150-151`). Candidates are the paper's first
     40 in the paper's weight order (`radio-writer.ts:13,41`). Stories the
     phone places itself carry no forecast, so playing them teaches nothing
     (`api_autoradio_settle.go:101`). Planned: G9.
3. **Self-development.** A mission forecasts, CI and staging settle, the
   lesson goes into the operating contract. The forecasts and their rule
   settlements are built (section 9.1). The lesson stroke is done by hand.
   Not re-read in code on this reading: CI and staging as teachers.

What is planned, all pending at `4a08761de` unless the line says otherwise:

| Station | What | Section here |
|---|---|---|
| G1 | an event or story has one identity however many computers saw it; today the event id hashes the computer id with the opening capture (`internal/agentcore/event_layer.go:296-299`) | 16 |
| G2 | `relayed_by` and `published_by` edges on every new capture | 15 |
| G3 | do-say for original publishers, settled by corroboration counted in host code | 14 |
| G4 | the front page scored on the same table | 14 |
| G5 | the graph's nowcast, and the paper's root stating forecasts | 16 |
| G6 | claims and entity do-say, in shadow | 14, 15 |
| G7 | this page, corrected (done by the change that wrote this section) | all |
| G8 | the radio desk's trust stroke; the take outcome called; a replayed skip re-settles | 8, 9.1 |
| G9 | every story the edition plays is a settled forecast | 8 |
| G10 | every message kind passes the four checks or carries no number | 17 |

## 9. The state on 2026-12-09

Read in code on 2026-12-09 at `4a08761de`. A line with no file reference was
not re-read in code on this reading and says so. Section 9.3 lists where this
reading differs from the earlier page and from the audit of 2026-12-08
([design/learning-paper-edition-radio-2026-12-08.md](design/learning-paper-edition-radio-2026-12-08.md)),
which is evidence and not authority.

### 9.1 The strokes as built

**Forecast.** Nineteen places in code write a forecast: a record or a field
that carries a probability stated before the outcome. That is my count under
that definition, counted by writer. The earlier page said fourteen and the
audit said 17; neither gave a list, so I could not reproduce either.

The sites, numbered once each: (1) engineering's own rule claims; (2) their
restatement; (3) management's round predictions on its Cast; (4) a
desk-to-desk Cast's `p_success`; (5) a sub-call Cast, research included; (6)
`Ask`; (7) `Escalate`; (8) `Feed`; (9) `Decline`; (10) a lease request; (11) a
Cast's hypotheses; (12) a final research Report's `p_complete`; (13) a Texture
write's `pSupported`; (14) a desk's own `choir.Precommit` with no rule; (15) a
claim posted to `/api/precommit`; (16) the radio's `p_heard`; (17) the install
review's seat prediction; (18) the prompt-bar route; (19) the disclosure
gate's distribution. A site can be in two rows when its kinds settle
differently. The Claude ledger (`docs/calibration/claude-ledger.md`) is a
document where the forecaster settles; it is not code and is not counted.

| State | Sites |
|---|---|
| Settled by a host rule, the owner's act, or a blind judge that is not the party | (1) tests_pass, freeze_within, paths_confined and completes, by host rules from receipts the runtime holds (`engineering_precommit_rules.go`); (2) the same claims restated (`calibration_e1.go:401`), off by default (`computer_setting.go:194`); (3) all but `verify_pass`: `owner_approves` and `approval_minutes` by the owner's act, `freeze_minutes` and `approved_within_rounds` by host events, `judge_accepts` by where the operation stands after management's verdict, which the per-shot review can change (`engineering_round_predictions.go:83`, `rlm_reduce.go:2014-2029`); (4) by a blind model judge once the round closes (`desk_cast_judge.go:392`, `types/desk_cast_judge.go:60`); (5) by the same kind of judge (`subcall_record.go`, `subcall_judge.go`); (13) by the support judge, a model (`textureowner/texture_cell_author.go:404`, `support_judge.go:546`); (16) by the listener's act (section 8) |
| Settled by the party itself (fails rule 1) | (3) `verify_pass`, which management states and management's own Verify settles (`rlm_reduce.go:2014-2029`; `types/commitment_rules.go:100-102` calls that Verify "the independent judgment"); (11) a Cast's hypotheses, settled by the recipient's own Report (`calibration_feedback.go:352-356`); (15) a claim, where the settler is the claimant unless another name is given (`calibration/records.go:375-388`) |
| Stated and never scored (no settler found in code) | (6) `Ask`: a linked Report or Reply writes a mechanical resolve whose verdict is "answered", which is not a score (`store/lifecycle_commit_act.go:142-188`); (7) `Escalate`, (8) `Feed` and (9) `Decline` are directive records, and the mechanical resolve applies only to a precommit-kind target (`:160`); (10) a lease request (`lease/lease.go:308-345`; the lease package writes no resolve); (17) the seat prediction (`installreview/review.go:439-470`; `agentcore/package_reputation.go:131` says "none is written yet"); (18) the prompt-bar route (`agentcore/prompt_router.go:333`) and (19) the disclosure gate (`disclosure_gate.go:611`), each a precommit record made from a host model's answer, with no resolve writer found |
| Waiting on a script nothing schedules | (11) a Cast's hypotheses, by an independent scorer, and (12) a final research Report's `p_complete`, a self-score by construction (`inbox_records.go:416-422`). Both settle only through `POST /api/calibration/settlements`. The only caller found is `scripts/icrl_calibration.py settle --write`; no timer, job or nix unit names it |
| Settled by a resolver it names, how often not read | (14) (`rlm_reduce.go:1252-1260`, `:1551`) |

The guard that catches self-settlement reads `SubjectRefs["outcome_emitter"]`
(`types.OutcomeEmitterRef`) and a `SelfFulfilling` hook
(`internal/trust/extract.go`, `selfFulfilling`). One writer exists since
2026-12-09: `roundPredictionRecords` stamps the Cast sender's desk on
`verify_pass`, `judge_accepts`, `owner_approves` and `approval_minutes` (the
kinds management's own Verify can decide under any decision and state the
settler handles, checked by a test: a failed Verify settles `owner_approves`
"no", and `approval_minutes` "no" once the stated interval has closed or
unresolved (censored) before it, `commitment_rules.go` `missedClock`; the stamp
over-excludes, the conservative side;
`freeze_minutes` is the clock's and is not stamped). Nothing sets the hook, and no other record
kind is stamped (engineering's own claims, Casts whose outcome is the sender's
act and `/api/precommit` self-settlements are not). The trust view's inputs
(`trustInputs`) read no precommit record, so today the guard is a dormant
fence: it bites on the day rule precommits are fed to the view.

**Outcome.** The trust view reads three kinds of evidence, not accuracy only
(section 9.1, Trust). The other two outcome questions (section 10) never
emit: no code writes a record's `Consequences` or the `Materialized` and
`Realized` inputs their extractors read (`internal/trust/extract.go:79,651,704`;
no writer found in `internal`).

**Lesson.** Absent for desks. Present for Autoradio's notebook (section 8).

- `CommitmentRevision` and `RetrievedByIDs` exist in
  `internal/types/commitment.go` (`:222-264`, `:336`) and nothing else
  references them.
- The acting pack is score-free by construction
  (`internal/types/commitment_views.go:105`), so it carries no settled
  outcome. The earlier page said the engineer's prompt tells it that
  `choir.Pack` shows how each claim settled; I did not find that sentence in
  code, so it is not confirmed.
- The calibration digest is an aggregate and reaches only desks that hold the
  perform-assignment grant, in the digest arm of a salted split
  (`calibration_feedback.go:69-71,575-581`). It ends in an instruction:
  "State your next probabilities with this record in mind."
  (`internal/calibration/calibration.go:410`). Management, Texture and
  research are not push desks, so the digest is not shown to them.

**Trust.** `GET /api/trust` derives a view from three inputs
(`internal/agentcore/api_trust.go:111-127`, `act_gate.go:250-285`):

- **E1, outcome:** desk Casts and sub-call Casts that a judge settled;
- **E3, fidelity:** each breaker trip, as evidence about the desk;
- **E6, owner:** each owner answer to a gated act, approve or reject.

The view has extractors for four more classes (refusals, platform events,
costs, and the peer and rule-claim branches). Nothing in `internal/agentcore`
supplies them, so they are empty. Rule claims, radio forecasts, claims-API
claims and every "never scored" site above never reach the view.

The view sets lease duration and feeds the act gate, at most every 30 seconds
(`internal/agentcore/leases.go:116-150`). The gate enforces only on installed
app desks that are not first-party; a first-party or unknown desk is observed
(`act_gate.go:87-96`). A publisher's record, as sentences with n, gates the
install ceiling (`install_review.go:275-295`, `package_reputation.go`).

**Hidden today (the rule 2 surface).**

- The 10% held-out sample of observations (`calibration/calibration.go:143-145`).
- The control arm and its salt: runs and Casts split by a salted hash
  (`calibration.go:160-175`, `calibration_feedback.go:114`).
- The owner-only trust and calibration routes (`api_trust.go`,
  `internal/apihandler/routes.go:39,55-56`).
- Not re-read in code: management's round predictions being dropped from the
  engineer's view, and whether the visibility classes and hidden audits of
  the earlier design were ever built.

### 9.2 What the evidence says

This is a measurement of 2026-11-04 from a document, not a reading of code,
and it was not re-read. From 341 settled claims across five test arms
([design/calibration-wiring-permutations-2026-11-04.md](design/calibration-wiring-permutations-2026-11-04.md),
section 0):

- Brier 0.211 against a base rate of 0.238. Perfect recalibration of the
  stated numbers would gain at most about 0.016.
- The gap is discrimination. The numbers barely separate rounds that pass
  from rounds that fail; `tests_pass` shows no skill over the base rate
  (n=128).
- Claims within one round correlate at 0.69. The unit of sample is the round,
  and the fleet did about 95 rounds a day.

A number about the self can fix only the small term. Knowing which situations
fail is the large term, and that is what a lesson about the task carries.

### 9.3 Where this reading differs

From the earlier page of 2026-11-14:

- Forecast sites: 19 by my count, not fourteen. The earlier page's table
  does not name the radio's `p_heard`, the prompt-bar route, the disclosure
  gate, the restatement, or the round predictions other than `verify_pass`.
- Trust reads accuracy only: changed. It also reads breaker trips and owner
  answers to gated acts.
- The radio's lesson stroke is built, and its outcome stroke runs.
- The engineer's prompt and the empty `choir.Pack`: not confirmed.
- "Management states about half of each round's claims": not re-read.

From the audit of 2026-12-08:

- 17 forecast sites: I count 19.
- 21 message kinds: I could not rebuild that list; section 17 gives the one I
  could read.
- Importance rows "deleted after 14 days": they are kept for 14 days after
  their story leaves the scored window (`scorer.go:43-45`).
- 27 social accounts that often relay: not confirmed. The source table has
  three types (rss, telegram, gdelt).
- "Sent back six times" for the root Texture: not confirmed in code.
- Line numbers: `frontrank/rank.go:216-290` is `:177-190`;
  `notebook/notebook.go:270-287` is `agentcore/api_autoradio_notebook.go:252-263`;
  `api_autoradio_settle.go:139-141` is `:134-140`. The other lines I checked
  held (section 9.1 and evidence file).
- Still true: Ask, Escalate, Feed, Decline, lease requests and the install
  review are never scored; `verify_pass`, Cast hypotheses and the claims API
  can settle by the party; the self-settlement guard's field is written for `verify_pass`, `judge_accepts`,
  `owner_approves` and `approval_minutes` only, and no precommit reaches the view; the gate enforces only on installed app desks; a replayed skip stays
  false; nothing calls the take outcome.

## 10. The outcome stroke has three questions

| Question | Asks | State |
|---|---|---|
| Accuracy | Were the probabilities right? | live |
| Importance | Did you weigh the consequences right? | designed, no inputs |
| Coverage | What did you leave out? | designed, no inputs |

Importance and coverage are refinements inside the outcome stroke, not
strokes. Both are stated in the forecast and scored at the outcome. A coverage
miss is the natural trigger for a lesson: a wrong probability can be fixed by
changing a number, but an omission had no number, so the only repair is a
lesson. Their design is in
`bayesian-trust-2026-11-04.md` (in git history prior to the 2026-12-16 archive prune),
section 3.4. Do not build their inputs (reference predictors, the critic
panel, the materiality catalogue) until the four strokes run somewhere.

## 11. Words

The four words are used in everything a person reads: docs, prompts, the
notebook, the pitch.

| Say | Instead of |
|---|---|
| forecast | precommitment, precommit |
| outcome | settlement, resolve, score |
| lesson | pack, calibration digest, revision |
| trust | alignment; and ceiling, lease, gate, breaker when the mechanism is not the point |
| the learning engine | prospective self-alignment, PSA |
| the notebook | (the listener-facing home of lessons) |

"Perspective" is the word for what a lesson changes. It belongs to the theory
and stays out of product language.

**Wire names vs. code concept (amended by R32, 2026-12-09).** The record kind
`"precommit"` is in the desk protocol lock (20.0.0 on 2026-12-09,
`internal/deskprotocol/version.go:6`), there is a `choir precommit` command,
and `precommit` appears in 51 Go files. Wire names stay compatible until a
protocol cut, **but** R32 ruled that lacking the four-stroke learning concept
in code is a defect to fix (and R39–R41 ruled that the REPL bundles the four
strokes with ordinary operations). Two words already have another meaning in
the code and must not be changed by blind search and replace: "forecast" is
also a hypothesis kind for a scheduled world event, and "settlement" is also
how a mission or a work item closes.

## 12. Why trust, and where it came from

The first three strokes each come from a technique that works. Forecast is the
lesson of pretraining: prediction is the universal verifier, and it turns
less verifiable work into more verifiable work. Outcome is the reinforcement
signal, made safe by rule 1. Lesson is in-context learning, the write-back.
The fourth has no ancestor in that lineage. It comes from the study of
persuasion and of institutions.

The owner's statements this page rests on, 2026-11-13 unless dated:

- "the point isn't primarily or merely to rename alignment to trust but to
  reframe through the lens of trust."
- "We will know we've succeeded when it's not a collection of rulings but a
  system which 'conducts' ... when it's coherent enough that it doesn't need
  explanation."
- On packs: "we currently document packs as per model but I've realized
  that's wrong."
- "I think we should call it a 4-stroke learning engine."
- "having a core that is both functional and marketable, that is, you can
  communicate it in a meme, is key for making it something which humans can
  hold in their mind."
- On whether a good record should mean less checking: "trust but verify,
  right? And obviously it depends on the stakes of the situation."
- 2026-11-14: "consider in light of not just machine learning but pedagogy."

The longer argument (perspective as the unit of intelligence, why plural
providers are more than horizontal scale, functional differentiation over
role names, trust as upstream of suggestibility) is the owner's and is not
restated here. [archive/signal-is-sparse-not-the-learner-2026-08-01.md](archive/signal-is-sparse-not-the-learner-2026-08-01.md)
makes the plurality argument in the repo.

## 13. Decisions ratified (2026-12-16) and remaining empirical questions

All eight design questions from the December redesign are now settled (mirrored
in [design/world-machine-spec-2026-12-10.md](design/world-machine-spec-2026-12-10.md),
section 7):

1. **Visibility:** "No hidden dossiers" is a human-privacy principle (all user
   personalization lives on the user's own computer as readable, editable text).
   For agent desks, feedback visibility is governed empirically by whatever
   improves future forecasts.
2. **Lessons vs. trust:** Lessons are about **world modeling**; trust is about
   **sources** (and desks/actors as channels), with natural crossover when a
   media institution or public figure becomes part of the story. Both are
   distinct projections derived from the same event tape.
3. **Horizon settlement on late attachment (TLC Finding 2, Law L3):** Start
   simple — wait a short grace buffer after the horizon so in-flight captures
   attach, then settle cleanly; keep raw append-only sources so smarter
   retroactive/advanced scoring can layer on later.
4. **Hypergraph citations & capture desk:** Keep `cites(event, event)` as the
   one stored event-to-event link for authored transclusions; a cited Choir
   story counts strictly as its underlying external outlets under the 2-outlet
   corroboration gate; the capture desk self-scores its reads and writes
   structured neighborhood collisions (`confirms / adds / repeats / contradicts`)
   while Texture desks score capture's compression against raw text.
5. **Reflexive warnings & sealed precommitments:** Keep clean seams now
   (intervention tag + envelope header stored separately from payload) and
   defer counterfactual math and timelock crypto.
6. **Personal vs. shared graph boundary:** Explicit publish acts for content,
   plus an opt-in path for **anonymous aggregate statistics**.
7. **Execution approach:** Aggressive hybrid — build the full unified
   hypergraph and four-stroke engine in ordered, verified phases so live
   feedback lets us course-correct as we build, starting with derisking the
   learning engine core (leaving Autoradio fixes paused until the engine is
   running autonomously).
8. **Idea-supervision UI:** Texture *is* the idea-supervision UI; no separate
   UI track needed.

**Remaining empirical questions (answered by live runs, not further meetings):**
- Which desk feedback views maximize Brier improvement without rubric gaming?
- Does the unified world-machine loop measurably improve Brier skill over time
  on lane CI, Autopaper prominence/nowcasting, and Autoradio (C120)?
- What carry-versus-exercise weighting curve and capture raw-read schedule
  converge best on live data?

## 14. Do-say: what is learned about a source or an actor

Added 2026-12-09 from the owner's words of 2026-12-08
([direction](design/owner-direction-autopaper-scale-and-learning-2026-12-08.md)).
Where a line below is a reading, it says so; the words are the authority.

The owner, 2026-12-08: "for the paper, the goal is to learn do-say scores for
entities and sources. thats basically the 'trust' which gets learned for
everything. indeed, the point is to learn trust. thats 4 stroke learning
theory".

**The lead's reading** (not the owner's words): a do-say score is how far
what an actor says matches what then happens or what it then does. Forecast,
outcome and lesson exist to produce it. The same holds for a source, an
entity, a desk, a publisher and another computer. The October design of
2026-10-14 defines the same relation under the name say-do (section 7 of
[reports/claims-events-entities-ontology-2026-10-14.md](reports/claims-events-entities-ontology-2026-10-14.md)):
the weighted share of an actor's checkable commitments that were kept, shown
with n and an interval, never as a bare number. This page uses the owner's
word.

**Status.** Theory, with one built relative and nothing built for sources.

- Built: `RulePrecommitSayDo` (`internal/types/commitment_rules.go:991`)
  scores our own engineering desk and has no caller outside tests. The
  October design's laboratory (`internal/claimslab/doc.go:3`) has no runtime
  wiring.
- Planned: G3 (original publishers, settled by corroboration counted in host
  code), G4 (the front page on the same table), G6 (claims and entities, in
  shadow), G8 (the radio desk's DJ, lesson lines and a take's publisher), G9
  (the edition). None is built.

**Settlement authority (amended 2026-12-09 afternoon, GD3 and R35–R36).**
The 2026-12-09 morning graph mission originally bound the build to "host code
settles, never a desk". That line was superseded later the same day: host code
handles mechanical counts and comparisons (independent-publisher corroboration
counts, multi-horizon prominence arrival counts, rule receipts), while agent
desks perform semantic scoring in the REPL alongside self-scoring, kept honest
by incoming world sources and self-versus-external differences (R35–R37). Still
binding: a score is shown with n, an interval, and "n too small" where it is,
never as a bare number; an actor that says only safe things reads
"uninformative"; no named person is scored in public; corroboration stays
required before publishing (never single-source publishing, R46).

**Nowcasting, multi-horizon prominence, and no penalty on agreement (2026-12-08
and R56–R58, R71, R77).** The owner, 2026-12-08, correcting the lead on
the front page: "the autopaper front page is a commitment to cover the
world's key events. the reason its all osint is its all stuff that is common
knowledge. if we show wacky or boring stories on the front page why are we
even doing it? so, we arent chasing the herd (other sources), we are
following what is heard around the world", and "i think youre trying to solve
for a bias which isnt there". So no term in a score penalises agreement with
what many sources carried. On 2026-12-09/10 (R56–R58, R71, R77), the owner
sharpened this further: **nowcasting** is the primary objective, **past** is
upstream, **forecasting** verifies it, and subjective 1–10 importance ratings
are replaced by **prominence** forecast at multiple time horizons at once
("will there be more news about this story, topic, entity or idea?"), while
rejecting single-source lead-time publishing (R46).

**Editorial feedback (K27, December 31).** Importance is the editorial
value. Predict reporting volume, substantive changes, specific claim
outcomes and upstream selection separately. A category's cardinal judgment
expresses local preference. It is not a forecast of importance. Send each
outcome down the recorded paths to the original forecasters. Score uptake
separately so Front cannot reward its own weighting by selecting a story.
Replay one changed input or weight at the original cutoff and evaluate
the proposed lesson on later cases before adopting it.

**Lessons and trust (ratified 2026-12-16).** Lessons are about **world
modeling** (updating how desks understand the world in context); trust is about
**sources** (and desks/actors as information channels), with natural crossover
when a media institution or public figure becomes part of the story. Both are
distinct, complementary projections over the same append-only event tape.

## 15. Attribution is structure

Added 2026-12-09. The owner, 2026-12-08: "many of our current sources are
themselves aggregators"; "indeed, we actually need to do a better job of
extracting sources from sources"; and when the lead filed that as a later
tactical item: "well, it actually isnt. its key for attribution and trust
learning"; "and for structuring the object graph".

**The lead's reading:** attribution is structure. The chain from a capture to
its original publisher, to the entity quoted and to the document cited is a
set of edges of the Autopaper object graph, not a side table. A do-say score
hangs on a source or an entity node, and a settled claim moves the
originator's score, never the relay's. A relay is scored only for what it is
responsible for: what it selects and how soon.

Why the theory needs it. Section 3 says the world settling a source's claim
cannot be flattered. That holds only if the settling reports are independent.
If two sources are relays of one origin they confirm each other falsely.
"N independent sources" therefore counts original publishers once each,
however many relays carried them. That is the problem of open question 1, a
teacher the student can write toward, in its source form.

**Status.**

| Part | State |
|---|---|
| Edges `captured_from`, `cites_capture`, `relies_on`, `mentions_entity`, `in_event` are registered | built (`internal/objectgraph/registry.go:289,361,370,374,378`) |
| A capture records its feed and its item's address; its outlet is that address's domain | built (`internal/sources/types.go`, `platform/capture_ready.go:128`) |
| Edges `relayed_by` and `published_by` on a capture | planned, G2; no code writes either |
| A claim node, and edges that say who said it and where | planned, G6; none exists |
| A source says whether it is a relay | planned, G2; the source table has no such field |
| Do-say hangs on source and entity nodes | planned, G3 and G6 |

Planned rules (mission, not built): attribution, scores and settlements are
append-only, carry when a thing was true and when it was recorded, and are
exempt from retention; extraction rides the capture batch's existing model
call and a quote that does not match its capture is dropped.

## 16. The learning is learning on a graph

Added 2026-12-09. The owner, 2026-12-08: "hmm, i realize that for the
learning really we are doing graph learning. we need to think of it that way.
the autopaper is really to be thought of as secondary to the corpus graph.
the corpus graph is evolving towards nowcasting and forecasting the world. we
learn dependability of entities, sources, and claims". And on the order of
work: "its all about the "object graph" -- learning trust".

**The lead's reading:** the system's primary object is the corpus graph (the
Autopaper object graph), not the paper. What is learned sits on its nodes:
the dependability of each entity, each source and each claim. A paper, an
edition and a newsroom are readers of the graph and contributors to it. The
graph's job is to say what is happening now and what will happen.

What this changes in the theory (incorporating R21, R26, R49–R53, R62–R69,
R73–R74, R83–R90). The Autopaper object graph is a **hypergraph**: nodes are
entities (including desks, R74), and events are non-local hyperedges over
entities across any span (including eras and ideas, R66–R67). Forecasts,
outcomes, and lessons are all events on the same graph (R72). Vector and
keyword similarity act as virtual hyperedges, including over compressions
(R69). The original Paper arrangement (R21, R26, R49, R53)
is the baseline for comparison under the 2026-12-29 ruling. The hierarchical
graph stands. Its specific organizational shape is open to experiment.
In the baseline the front page
RLM sits at the root, taught by its beats and the world (never directly by
reader attention), above beat sub-RLMs and offbeat desks, above persistent,
addressable story Texture sub-RLMs. Overlapping stories across beats are
encouraged when each cites and transcludes existing Choir stories and
retrievable predictions (R62, R64, R73). Nothing leaves an event even by
allegation, and late attachments stack lazily until queried (R83–R84).

**Status.** Mostly planned; two early foundations landed in `7a04185c2`
(G2a capture attribution edges and G1 step 1b host-side event-identity routes,
though no guest writes to the graph-event routes yet). Full reconciliation of
code and hypergraph schema waits on the unified spec
([design/world-machine-spec-2026-12-10.md](design/world-machine-spec-2026-12-10.md)).

## 17. Every message is a learning signal

Added 2026-12-09. The owner, 2026-12-08: "the precommitment records protocol
is of course correct. philosophically it includes other terms like psa and
now 'four stroke learning engine'. every message must be a learning signal".

**The lead's reading:** the protocol between computers is the precommitment
record, not a new thing. Every message that crosses is a forecast that some
outcome later settles, so no message is only traffic.

**The rule, with its four checks (amended for R34–R38).** A message or
bundled REPL operation is a learning signal when all four hold:

1. **It carries a forecast.** A probability stated before the outcome.
2. **An outcome meets it with external grounding.** Either host code, a world
   arrival, or an external desk settles it directly, OR a self-scored
   read/retrieval/delegation forecast is paired with supervisory, inverse,
   cross-desk, or world scoring so the self-versus-external difference exists
   (rule 1 as amended by R35–R37).
3. **The result returns to the sender.** At its next decision, using whatever
   feedback view empirically improves future forecasts (rule 2, R37, section 6).
4. **It moves trust.** The record feeds relational trust / reputation.

A message with no possible outcome carries no number.

**Where the code stands**, read on 2026-12-09 at `4a08761de`. The numbers
refer to the sites of section 9.1. I could not rebuild the audit's list of
21 kinds from code. This table is over the 19 forecast sites; the acts that
carry no forecast (Reply, Resolve, Disagreement, Retract, and the platform
Notice, `internal/types/commitment.go:46-75`) fail the first check by
definition. The audit's product events (capture arrival, op-ed and feed
records, steer and topic pick, take published, story version) were not
re-read.

| Message (site) | Forecast | Another settles | Returned to sender | Moves trust |
|---|---|---|---|---|
| Desk-to-desk Cast `p_success` (4) | yes | yes, blind judge | no | yes |
| Sub-call Cast (5) | yes | yes, blind judge | no | yes |
| Radio `p_heard` (16) | yes | yes, the listener | yes | no |
| Engineering rule claims and restatement (1, 2) | yes | yes, host rule | partly: aggregate digest, engineering only | no |
| Round predictions (3) | yes | yes, except `verify_pass` | no: the stater is not a digest desk | no |
| Texture write `pSupported` (13) | yes | yes, a model | no | no |
| Cast hypotheses (11) | yes | no: the recipient, or an unscheduled script | no | no |
| `/api/precommit` claim (15) | yes | the claimant may settle | partly: it reads its own calibration | no |
| Final Report `p_complete` (12) | yes | no: an unscheduled script | no | no |
| A desk's own `choir.Precommit` (14) | yes | not read | no | no |
| Ask (6), Escalate (7), Feed (8), Decline (9) | yes | no | no | no |
| Lease request (10) | yes | no | no | no |
| Install review seat prediction (17) | yes | no | no | no |
| Prompt-bar route (18), disclosure gate (19) | yes | no | no | no |
| Op-ed gate's per-question distribution (not in the 19; `oped_gate.go:271-273`) | yes, a model's judgment of a text | no, and none is possible: it is a classification, not an outcome | no | no |

Of these rows none passes all four. Three pass three: the two Casts and the
radio. The audit reached the same result (none passes all four, three pass
three) over a longer list. "Returned to the sender" is no for the Casts
because the acting pack is score-free by construction and the digest does not
reach the desks that send them (section 9.1).

**Built, G10 slice 1 (2026-12-09, yellow).** The enumeration is a test:
`internal/messagekinds` (`table_test.go` is the table of 22 forecast rows,
where this page's sites 3 and 10 are split in two by who settles, and 13 rows
that carry no number; `kinds_test.go` derives every intent, request kind,
directive subtype, record kind and record body from the code and fails if one
has no row). It pins today's failures as a ratchet, so a fix must remove its
pin. It reads one thing the table above does not say: the install seat
prediction has a trust reader (`package_reputation.go` `reviewOutcomes`, which
reads a seat prediction that has a resolve), but no code writes that resolve,
so nothing reaches it.

**Planned (G10, unified into the world-machine cut).** One rule applied
everywhere: every bundled REPL action and inter-desk message carries its
forecast and names how it is grounded; self-scores sit beside external/world
outcomes so the difference is produced; the result returns at the next wake;
a message with no possible outcome carries no number. The mailbox between
computers applies the same rule across computers.
