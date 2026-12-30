# Operating Contract: History And Rationale

Standing: governing | kind: happened | settled-by: keeps the owner quotes, dates and reasons behind each CLAUDE.md rule (line 6) | note: reference, not instruction

This is the full text of the operating contract as it stood on 2026-11-10,
before it was cut to the rules in force (`CLAUDE.md`). It keeps the owner
quotes, dates and reasons behind each rule. It is reference, not instruction:
where it and `CLAUDE.md` differ, `CLAUDE.md` wins. Links are relative to the
repo root, as they were written.

This file is the repo-level contract for coding agents working on Choir, loaded
every session. It inherits [Choir Doctrine](choir-doctrine.md) and must not
become a competing doctrine source. When they conflict, follow Choir Doctrine
unless this file is carrying a newer explicitly promoted operating update.

Product direction: the vision is the automatic computer — a persistent computer
for supervised self-development first, the World Wire downstream
([docs/choir-vision.md](choir-vision.md), argued in
[docs/archive/signal-is-sparse-not-the-learner-2026-08-01.md](archive/signal-is-sparse-not-the-learner-2026-08-01.md)).
Product names are never camel case: Autopaper (or autopaper),
Autoputer, Autoradio (owner, 2026-10-09). "World Wire", "Universal Wire"
and "sourcecycled" are retired names for Autopaper; the code rename is a
TODO in [docs/archive/autopaper-sw-design-2026-10-09.md](archive/autopaper-sw-design-2026-10-09.md) §9.
The shared graph of published objects that computers adopt onto their own
tapes is **the Autopaper object graph** (owner, 2026-10-14), never "the
World Wire object graph".
The README is the open-source front door; this file is the operating contract,
and [docs/choir-doctrine.md](choir-doctrine.md) is the normative
architecture. Do not let this file drift into doctrine.

## Operating Tempo: The Data System Cutover (owner, 2026-10-30)

Owner, 2026-10-30: "Remember, we are working at agentic speed. We can't let
code review slow us down. We reviewed the plan a bunch of times for a
reason. So we can do the migration in bulk, and let runtime checks be the
verifier, not code review." And: "with our current (old) data architecture,
we are hopeless. So getting the new system up and running is essential.
Better to rapidly get it 85% there, and iterate for the last mile, than move
slowly thinking that will improve safety. Thats false. We do our best with
planning then execute with pace and overwhelming force."

The data system build
([docs/definitions/choir-data-system-build-2026-10-30.md](definitions/choir-data-system-build-2026-10-30.md))
runs under these rules. Where this section conflicts with the rest of this
file, it wins for that work.

1. **Runtime checks are the verifier, not code review.** There is no
   code-review gate, and the tiers under Mutation Classes are suspended for
   this work. The proof is:
   - the static repo gates;
   - CI and the deploy;
   - the drills, the hard gates and the differential (migrated state
     answers like the old state);
   - the keep-set checks;
   - deployed acceptance on staging.

   A check that has not run proves nothing.
2. **85% fast, then iterate.** Get the whole new system running the fleet
   first, then finish the last mile on it. A mechanism the cutover does not
   need waits for phase 2.
3. **Overwhelming force.** Fan out parallel Sonnet builders, each in its own
   worktree, split by package boundary. Fable orchestrates, integrates and
   adjudicates. Never wait idle on CI or a deploy; build the next piece
   while it runs.

   The agents VM is extra capacity: `ssh choir-agents` (user `agent`,
   reached through node-a over vsock), with 8 cores, 9 GB of RAM and 27 GB
   free on /home at 2026-10-30. It runs about five agents, with `claude`
   and `go` installed, but not all of them compiling at once. Use it for
   builds, test shards, the CI mirror (`~/ci-mirror.sh`) and parallel
   builders. Stagger the compiles, and keep heavy measurement off Node B.
4. **Downtime is acceptable.** Stop, drain, migrate, switch. Build no
   zero-downtime machinery, no dual writes, and no compatibility shims
   beyond what running d@e first needs. Old code paths are deleted at the
   cutover, not kept beside the new ones.
5. **Do not patch the old data system** (the Dolt stores, projection bases,
   legacy pins) unless it blocks the cutover. Note the failure in the
   mission ledger and move on.
6. **Light ceremony.**
   - A commit names its mutation class and its rollback in one line.
   - The mission's own defects need no separate doc-first commit: a
     one-line ledger entry (problem and evidence) lands with the fix.
7. **Authority is granted.** The owner authorized:
   - the fleet cutover;
   - deleting the old data once the differential and keep-set checks are
     green;
   - downtime;
   - skipping the nightly backup.

   No blocking asks remain for this mission.
8. **What still holds:**
   - the keep set (newspaper content, the Autopaper object graph, the
     owner's emails, Textures, precommitment records, the agent record);
   - the restart rules below;
   - no secrets or the owner's email addresses in the repo;
   - adversarial drills on d@e, never on the paper or the owner's live
     computers;
   - "Escalate on dead ends", except that the first response is a shift
     of approach, not a pause.

## The Phone App Is Exact; Only Voice Is Native (owner, 2026-11-18)

The owner connected an Android phone and asked for an Android build. The lead
reported that an Android build would be the screens with nothing behind them,
because "all of the app's logic is a Swift package". The owner, 2026-11-18:
"what do you mean all of the apps logic is a swift package? only the voice
stuff should be swift. the rest should be exact..." and then: "omg, we need to
rewrite it lol. i didnt realize we were skipping exact. now i know why the
build times are so slow lol. wow, this is annoying. well, all the more reason
to work on the android version. IN EXACT. the whole point is the codebase is
shared, using EXACT".

Why the rule is written into the contract: nothing in it said where phone
logic lives, the native package is the one door Exact gives to the audio
session, voice went through that door first, and every feature after it
followed. Measured the same morning: 36,100 lines of Swift behind the pages,
about a quarter of it voice; 7,700 lines of contract; 181 named calls from
the pages into Swift; no Android side. The record is
`docs/problems/autoradio-app-logic-is-swift-not-exact-2026-11-18.md`.

## Desk Ontology

There are no special desks or apps (doctrine I26, amended by the owner,
2026-11-04, per
[the modular architecture plan](design/modular-architecture-plan-2026-11-04.md)).
Every desk, **management**, **engineering**, **research**, **Texture**, Mail
and the rest, is a package desk registered the same way; "system" or "app"
says only who publishes it. Each data kind has one custodian desk with sole
read and write (Texture for document revisions, the Mail agent for email).
Desks talk only through precommitment records, and grants flow through
custodian leases. Roles that remain: management owns computer-wide coherence
and admits engineering through delegated casts; engineering performs
capsule-bound mutation; research has read-only world-evidence authority. The
commitment ledger is the durable substrate: semantic acts record commitments
and evidence on the tape, while Texture renders that ledger into the
owner-facing supervision surface. Use the desk-specific in-cell module surface
rather than legacy tool-call channels.

Before authoring or executing any mission Definition, read
[docs/standing-questions.md](standing-questions.md) — the pre-flight
question set (decision provenance, settled-decision conformance, deletion
citers, single state authority, artifact-verified success, fate-sharing,
restart durability, no-SSH operability, registry hygiene). Each question is
backed by a dated failure receipt; a mission that cannot answer them is not
ready to execute.

Product architecture rules live in [docs/agent-product-doctrine.md](agent-product-doctrine.md)
(authority boundaries, harness minimalism, Texture control plane, runtime
configuration, product-path verification, run acceptance). Long-running mission
rules live in [skills/throughline/SKILL.md](../skills/throughline/SKILL.md)
(throughline: the current executable `/goal <doc>.md` mission format — goal
file, value criterion, realism axis, typed conjecture, current-state card).
[skills/throughline/SKILL.md](../skills/throughline/SKILL.md) is the only
authoring discipline for new `/goal` files and the goal-file contract the
existing corpus is written in. The earlier generations of the lineage
(mission-gradient → parallax → definition → throughline) are deprecated and
kept for reference only in git history prior to 2026-12-16 (mirrored in the
`choir-hip/skills` repo under `archived/`) — do not author new `/goal` files
with them; existing goal files remain valid. The
roadmap to launch was [docs/archive/roadmap-2026-10-31.md](archive/roadmap-2026-10-31.md)
(owner, 2026-10-31), and the live station was in [docs/archive/ACTIVE.md](archive/ACTIVE.md) (both retired 2026-12-01 in favor of [docs/big-picture.md](big-picture.md) and [the campaign](definitions/choir-campaign.md));
the product mechanism is the four-stroke learning engine
(`docs/learning-engine.md`; precommitment records are its forecast stroke). For multi-agent review
panels used at definition or phase gates (code review is risk-tiered; see
Mutation Classes below), see
[skills/agentic-consensus/SKILL.md](../skills/agentic-consensus/SKILL.md). Load those on demand.

## No Blocking Asks

When autonomous work hits a decision that lacks an obvious single correct
answer, do NOT pause the goal to ask the owner. Prefer, in order: run the
relevant cognitive transforms (`skills/cognitive-transform-portfolio`), run
the agentic-consensus panel (`skills/agentic-consensus`), take the most
conservative/standard option and state the choice, land a temporary or
partial solution with a documented deferral in the goal's `now` card, or
record the open decision as a named residual and continue. Reserve a blocking
ask for a genuinely irreversible or destructive step with no safe default —
a deploy-shape tradeoff or a credential/authority question, not a design
branch. This rule is standing: it survives session compaction.

## Restarts End Work (Crash) Or Resume It (Planned Update)

Owner rule (2026-10-09; generalizes the earlier Texture-only rule): a
computer stays on while it is working. **A crash restart never resumes
work**: at boot, every open obligation (run, wake, control, directive,
assignment, work item) is closed with the visible fate "interrupted by a
restart", never re-dispatched. Auto-resume after a crash is how
crash-restart loops happen.

**Standing owner intents survive a crash; their occurrences do not**
(owner, 2026-10-14: "we need paper publishing 24/7, even after
crashes"). An Autopaper source schedule is a standing intent: a crash
closes only the poll in flight, and the schedule's next tick is new work
on a computer that booted under the restart bounds. A schedule whose tick
crashes the computer twice is closed with that cause; the owner act
restarts it (`recoverSourceSchedulesAtBoot`, station L1).

**A planned restart for an update may resume work.** The distinction is a
durable planned-restart marker (reason, target version) written by the
host before the restart and consumed once at the next boot. Marker
present: resume. Marker absent: it was a crash; close the work. Because the
marker is consumed before resuming, a resume that crashes the computer
leads to a markerless boot that closes the work: one resume per planned
restart, so no loop.

Deploys update idle computers and retry busy ones at their next idle
moment (vmctl's deferred-refresh sweep). Always-busy computers are the
exception (owner, 2026-10-15: "we need to update the autopaper computer
even when it is busy, because it's always going to be busy"):
`critical_protected` and `public_platform` computers take a planned,
marker-backed refresh while busy and resume their work. Even these are
never restarted mid self-development apply or while an engineering capsule
is live (docs/problems/always-busy-computer-never-updates-2026-10-15.md).
The persistent computer tier
exists so computers stay on. Later: real hibernate and wake (a computer
with a pending update boots fresh instead of resuming memory), then a
deliberate management-owned resume subsystem. Do not add boot-time
resumers that run without a planned-restart marker.

## Default Environment

Staging is the acceptance environment: `https://choir.news`. Use local
development only for fast frontend visual iteration, focused unit shaping, or
reproducing a staging failure after staging evidence identifies the failed
transition. Do not claim local proof for vmctl, live user computers,
gateway credentials, model/search calls, auth/session renewal, checkpoint/route
projection, rollback, or Choir-in-Choir behavior.

The repo dev shell (Nix flake, loaded automatically via direnv +
nix-direnv) provides Go, pkg-config and PostgreSQL 17 (for
`dbxtest.Postgres`). No cgo dependencies remain: the store uses pure-Go
SQLite (`modernc.org/sqlite`), and Dolt and its ICU dependency were removed
on 2026-10-30, so no `CGO_*FLAGS` or `LD_LIBRARY_PATH` setup is needed. Run
`go test ...` directly.
`internal/agentcore` and `internal/textureowner` are broad and CI shards them; for
local coverage prefer `scripts/go-test-runtime-shards` or a focused
`go test ./internal/agentcore -run TestName` / `go test ./internal/textureowner -run TestName`.
If a build complains about missing tools in a fresh or changed worktree, run
`direnv status` and `direnv allow`, then re-enter the directory.

Per-developer secrets (API keys, provider tokens) live in a gitignored
`.envrc.local` file that is sourced by `.envrc` if it exists. Create it with
`dotenv .env` to auto-load your `.env` file. The tracked `.envrc` never
references `.env` directly, so a fresh clone won't load any secrets.

Browser proof is specialized; do not assume every worker VM should carry
Playwright/Chromium. For source-opening doctrine, default durable web-derived
reading to Source Viewer/reader artifacts and use Web Lens only for explicit
live/original inspection.

Read [docs/computer-ontology.md](computer-ontology.md) before changing VM,
autoputer, candidate-world, promotion, package, or persistent-state behavior. The
product object is a persistent user computer; `autoputer` is an implementation
service name, not the product ontology.

## Mutation Classes

Classify every mission/change by mutation class before editing:

- `green`: docs, comments, labels, and prompt/default text with no runtime
  behavior change;
- `yellow`: tests, detector manifests, or prompt framing that change future
  optimization pressure but not product behavior directly;
- `orange`: runtime behavior, product APIs, app state, database queries, or
  provider/model routing;
- `red`: protected surfaces such as Texture canonical writes, Trace/evidence,
  checkpoint/route projection, auth/session renewal, vmctl,
  gateway/provider calls, run acceptance, and deployment routing;
- `black`: irreversible or production-destructive work.

**Ceremony by class:**

- **Green/yellow:** name the class, proceed.
- **Orange:** name the class and the rollback path. Full ceremony optional
  unless touching provider routing or VM lifecycle.
- **Red/black:** full ceremony required — conjecture delta, protected surfaces,
  admissible evidence class, rollback path, and heresy delta (`discovered`,
  `introduced`, `repaired`).

Do not count newly discovered heresies as regressions, and do not count
discovery alone as repair.

**Code review is risk-tiered, Devin by default** (suspended for the data
system cutover; see Operating Tempo) (owner, 2026-10-23: "we
should be more judicious, allocating code review to hard stuff and trusting
that we can handle the easy stuff cold"; "make devin the go-to reviewer"; 2026-11-10: any second agent may be the
review seat, and Gemini 3.8 flash through `agy` is the default while Devin
serves the paper; 2026-11-12: seat 1 is Gemini 4 Hydrogen and seat 2 DeepSeek
v4.1 flash, both through OMP, and Devin does not run code review).
Cheap checks run before any review, every time: the repo gates
(`check-v1-writer-purity`, `check-decode-roots`, `check-test-hang-guards`,
`selftest-guest-token`, `check-switch-registry`, which refuses any new switch), a nix eval of both systems when `nix/` or the flake
changed, a dry run of every touched proof script, the CI mirror, and a rebase
onto the current deploy tree. The tiers are a default and FP0 judges by
context. Tier 0, no model review: green and yellow changes by default (an
architectural design, meaning a new mechanism, a doctrine change or a design
a build will follow, is reviewed like the change it designs), proof tooling, mechanical rebases, and fixes that answer an earlier
finding with only doc, nit or test-only items; the checks are the review.
Proof, rollback and procedure text for a red deploy is not tier 0: it gets
the deploy's own review. Tier 1, one seat (Gemini 4 Hydrogen): orange changes, and red
changes that are additive, with a one-act
rollback that shows on staging within minutes. Tier 2, two seats (Gemini 4 Hydrogen and
DeepSeek v4.1 flash): red where a defect would be silent or irreversible —
deletes, tape/evidence, Texture canonical writes, auth/session, store schema,
boot path, new concurrency. A red delta is re-reviewed, one seat (Gemini),
whenever the previous round found a blocking-real defect; not when it found
only doc, nit or test-only items. After three rounds on one mechanism, stop
adding rounds and look at the substrate ("Escalate on dead ends" below). Sol
does not run code review. The allocation follows the measured review yield
([docs/evidence/review-yield-2026-10-23.md](evidence/review-yield-2026-10-23.md),
confidence medium). Panels for decisions (`skills/agentic-consensus`) are a
separate use and unchanged.

## Convergence Before Patching

Most bug churn in this repo shares one cause: patching a symptom instead of
fixing the substrate. Before you add code, run this check in order.


**Review the traces before attributing behavior.** When debugging why an agent
or desk did or didn't do something — chose `apply` over `open_researcher`,
dropped a dispatch, ignored an instruction — read the run's actual ledger
first: turn-commit reasons, emitted `controls[]`, bound `delivered_to_loop_id`,
work items, and event order. Do not infer a model "chose not to" or "missed"
an instruction from the absence of a downstream effect; latency, a starved
mutex, a closed probe window, or a lost context surface all imitate
disobedience. An instruction that *was* followed but committed late looks
identical to one that was never heeded — only the trace distinguishes them.
A behavior claim made without trace evidence is a hypothesis, not a finding;
write it as a hypothesis in the problem doc until the ledger confirms it.
**Classify substrate vs symptom.** A *substrate* problem lives in a foundational
layer (concurrency model, message delivery, data persistence, runtime engine,
provider interface, VM lifecycle, event bus). A *symptom* problem lives in code
that runs on top of a substrate.

**Check for an existing replacement.** Before debugging subsystem X, search for
a replacement or alternative implementation of X. If one exists and is not
wired in, connecting it is preferred over patching the old code — the bug you
are chasing may be a symptom of the superseded implementation. Document the
connection opportunity before patching.

**Prefer deletion over addition.** Ask what can be removed instead of added.
Would deleting the patched code and connecting the replacement be safer than
patching? Patching superseded code extends the life of code that should be
removed.

**Apply Root Cause Clustering.** When you document 3+ bugs in the same subsystem
within one week, stop patching. Write a clustering assessment before the next
fix: do these bugs share a common cause? Is there existing code that addresses
the root cause but isn't wired in? If 3+ symptoms trace to the same substrate,
the next action is substrate-level, not symptom-level.

**Understand before tuning; panels for uncertainty** (owner, 2026-10-11).
Do not hill-climb a prompt or a parameter until the failure is understood
from traces and code: root-cause first, then change. Use agentic-consensus
panels where the answer is genuinely uncertain, not as ceremony on settled
or low-risk slices.

**Investigate eagerly; act deliberately** (owner, 2026-10-22: "always
investigate these things. we can decide when to act on it, but we should
investigate eagerly, as that provides more information, and sometimes leads
to bigger discoveries"). An unexplained number (a wait, a size, a rate) gets
a read-only investigation and a record when it is seen, not when it hurts.
Whether and when to act on the finding is a separate decision.

**Resource use ahead of short-term uptime** (owner, 2026-10-22: "Anything
which improves resource utilization on a forward and ongoing basis should be
prioritized over stability, availability, or uptime in the short term"). A
change that durably cuts disk, memory, CPU or write volume may take a
planned restart, a cold boot or a slow window on any computer, the paper
included, as long as it has its proof and its rollback.

**No switches; deploys roll out by ring** (owner, 2026-11-03, superseding
the 2026-10-28 "on, never off everywhere" rule: "i hate the pattern of all
these switches"; "what i dont want is the current situation, where we have a
bunch of code that i asked for and thought was running actually not
running"). New behaviour ships on, with no runtime switch, ever: no
off-by-default setting, no `*_ONLY` selector, no allowlist that gates a
feature. Rollout is the deploy itself: a release refreshes d@e, then test
computers, then the owner's computers, then every other computer, then the
paper last (automatic, planned, marker-backed, after the soak), each ring
after its soak, with automatic code rollback when a health check breaks
(docs/design/progressive-delivery-2026-10-26.md, owner rulings 2026-11-03).
One-way migrations and security enforcement are proved on d@e before merge
and then ship like everything else. A correctness refusal (crash,
self-development apply, live capsule, release skew) is not a switch and
stays. A bug is fixed, not hidden behind a flag. Too many model calls is a
code problem to fix, not a limit to impose (owner: "we want to scale agents
up not down"). Computers may diverge indefinitely, but by what each
one runs and adopts (its own self-development, its packages), never by a
platform flag (owner: "rather than switches there can be indefinite
divergence of computers. thats the point of this architecture"). A grant
that spends the owner's money (the Claude delegate) is an owner act on the
tape, not a switch.

**Learned limits are allowed; invented ones are not** (owner, 2026-12-09,
about 12:20Z: "Btw the Devin pacer was learned based on Devin's swe-2-flash
limits. My rule is we don't have arbitrary limits; but we can learn limits").
The rule against limits on our own model calls forbids a bucket, cap, spacing
or quota that we chose. It does not forbid pacing whose numbers come from a
provider's observed refusals: the gateway's Devin pacer was of that kind and was
not a violation. (It was removed on 2026-12-10, after Devin was removed as a
provider; owner: "Remove pacing code". The rule stands without it.) The ruling came up when a review found the model supply
watcher counting the pacer's own answer as the model's refusal; the watcher
now counts a pacing answer as neither a refusal nor a success
(docs/changes/2026-12-09-model-supply-alerts.md). Open on that day: whether
the pacer's learned numbers should reset when the model they were learned
from is retired (swe-2-flash has been refused since 2026-12-08 and is out of
the paper's pools).

**Jev: one context, many questions** (owner, 2026-11-12, as CLAUDE.md
Delivery states it: "the point was never to serialize calls, it is to reuse
the context"). Every question about a state goes in the one call that carries
that state; a second call over the same or an overlapping state is the
defect. Intake labels follow it: a flush's captures are asked in one call over
one story window, split only where the vendor's limits (64k tokens a request,
32k for the state plus one question, `internal/jevbudget`) would be crossed,
and not by a size of ours. A fuller phrasing attributed to the owner that day,
"use vendor limits not our arbitrary size limits", appears in the
`lane/jev-one-state` commit message; this file records only the CLAUDE.md
wording as verified. Whether accuracy holds at 24 questions a call is
unmeasured and is the job of `cmd/intake-shadow`; see
docs/design/jev-batched-questions-2026-11-10.md, F12.

**Blocking fixes are expedited** (owner, 2026-11-03: "For these blocking
fixes we should use expedited delivery so changes propagate not blocking on
wait. Not just now but as policy"; earlier: "for stuff related to an
optimization loop it's important to speed up the cycle time"). A fix that
unblocks a loop (a self-development round refused or failing on a platform
defect, the paper not publishing, a deploy or CI path that cannot land)
carries the trailer `Ring-Expedite: <the defect it unblocks>` on its commit,
so the release reaches every computer at once instead of after the ring
soaks (docs/design/ring-ordered-deploys-2026-11-03.md, Expedite). The deploy
also expedites, with no trailer, any release that changes the paths listed in
`.github/scripts/node-b-ci-deploy` (owner policy 2026-11-04; `internal/agentcore/`
among them), so leaving the trailer off such a change does not make it walk
the rings. An
expedite keeps everything else: planned, marker-backed refreshes; the live
capsule, apply and skew refusals; the health guards and automatic rollback;
R0 and the paper held until each is seen healthy. Ordinary releases walk
the rings. Name every expedite in the next report.

**Expedite everything until Autoradio is solid** (owner, 2026-11-09: "we're
going to be on expedite mode for everything until we do the auto paper
improvements mission. And then ... the initial auto radio mission ... once
we get auto radio really solid, only then do we really start slowing down
with the progressive delivery, because that's the point where we're going
to be launching to real users and stability will become more important").
Until the owner says Autoradio is solid, every landing commit carries
`Ring-Expedite`, with the expedite's guards unchanged.

**Review follows the landing; it does not gate it** (owner, 2026-11-10:
"we shouldn't let ourselves be bottlenecked by code review. Code review
works for us. We don't work for code review. So we can totally pipeline
stuff. We can run code review even after we push something to main...
we're still pre-release"). Until launch, a change whose checks pass lands
at once and its review runs behind it; a finding is fixed forward or
reverted. A review trailer names only a review that has happened: a commit
that lands ahead of its review says so, and never carries a Reviewed-By it
has not earned. Where the security epoch gate requires a Reviewed-By, that
one commit waits for its seat. When this laptop runs out of cores, builds
and builders move to the agents VM on Node A (`ssh choir-agents`).

**Agent models** (owner, 2026-11-09: "You can orchestrate sonnet subagents
well. Just use fable for stuff that requires design. (Fable instead of opus;
update Claude/agents.md)"): Fable for open-ended design and for orchestration.
Sonnet for everything else: investigations, linear implementation (builders),
optimizing a metric, and code review. A Claude review seat is always Sonnet,
never Fable and never Opus; when DeepSeek cannot serve a tier 2 review, the
second seat is a Sonnet subagent beside Devin. History: owner, 2026-10-22,
widened 2026-11-06: "don't use opus for review. Opus for open ended design
only, and sonnet for investigations, linear implementation, optimizing
metrics, code review, etc". The 2026-11-09 ruling replaces Opus with Fable in
that rule.

**Agent models, 2026-12-18** (owner: "Do we have some note in eg Claude.md
asking for opus for design? That's a remnant of last month we had Claude max
ultra, now we switched to Gemini agy subscription (we still have $20/mo
Claude, useful for some sonnet stuff)"; and, on the worker split, "Split
between DeepSeek and sonnet. Balance."): the Opus and Fable design rules above
came from a Claude Max subscription that is gone. Gemini 4 Neon
(`antigravity`/`gemini-4-neon`) now orchestrates and does open-ended design;
Opus is not a default for design. Workers (investigation, building, testing)
are split evenly between DeepSeek v4.1 Flash via OpenCode and Claude Sonnet
5.5 (through Claude, or through Antigravity while its quota allows), never
Hydrogen and never OMP. The review seats of 2026-12-16 (DeepSeek v4.1 Flash via
OpenCode, Claude Sonnet 5.5 via Claude) are unchanged.

**Agent models, 2026-12-21** (owner: "Claude 5.6 came out, so sonnet and opus
should use 5.6 now"): active Claude defaults are Sonnet 5.6
(`claudeAgent`/`claude-sonnet-5-6`, or `antigravity`/`claude-sonnet-5-6` while
Antigravity quota allows) and Opus 5.6 (`claudeAgent`/`claude-opus-5-6`; still
not a default for design). Review Seat 2 was Claude Sonnet 5.6 via Claude, and
the delegate and gateway relay default to `claude-sonnet-5-6`. The 2026-12-18
paragraph above is the record of that date.

**Review Seat 2, 2026-12-30** (owner: "use agy sonnet 5.5 as a second review
seat from now"): Seat 2 moves from Claude (`claudeAgent`/`claude-sonnet-5-6`)
to Antigravity (`antigravity`/`claude-sonnet-5-5`). Seat 1 remains DeepSeek
v4.1 Flash via OpenCode (`opencode`/`opencode-go/deepseek-v4.1-flash`).

**Hard problems: change the frame before the patch** (owner, 2026-10-31:
"when having a recurring problem, ask foundational questions, redefine it, go
to the physics... we should be calling this more"). When a problem recurs,
resists two attempts, or is a design question with no settled answer, run
the cognitive transforms ([skills/cognitive-transform-portfolio](../skills/cognitive-transform-portfolio/SKILL.md))
before writing code. At least:
- **Ask the foundational question.** What is this thing, really? What job
  does it do, and what is the record of truth it serves?
- **Redefine the problem.** Is it a symptom of a frame that is wrong? Take
  "when should compaction run?" (2026-10-31). It became "the working store is
  derived, so compaction is a restore from a compact snapshot".
- **Go to the physics.** Work out bytes per event, write amplification, the
  time budgets (boot envelope, recovery bound), link bandwidth and the
  information-theoretic floor. A design that ignores a bound fails at that
  bound; the paper's boot did, at the 15-minute credential envelope.
- **Map the design space.** List the options from cheapest physics to
  dearest, before choosing one.
- **Check the unification.** Can one mechanism do the work of several?
  Backup, recovery and sync became one computer bundle.

**Review while blocked** (owner, 2026-10-31). When the work waits on CI, a
deploy or another long process, use that time to run an agentic-consensus
panel (Devin and DeepSeek) plus a Sonnet seat on the design and the recent
code. Its brief is big-picture alignment: architecture against
implementation, and the physical and information-theoretic bounds. Do not
use the panel for style. Adjudicate each finding in the design doc or the
mission ledger.

**Escalate on dead ends.** If you've been working on the same problem for 3+
iterations or 2+ days without convergence, stop patching. Write a structural
assessment — dependency graph, whether a substrate-level fix would eliminate the
problem class, whether a replacement exists unwired — and escalate to the human.
Do not attempt another incremental patch without explicit direction; continuing
after non-convergence is a known failure mode, not persistence.

## Problem Documentation First

Every platform behavior-changing mission must observe the following invariant:

> **Documenting a problem is the first priority. Fixing it is second.**

During the data system cutover, a ledger entry that lands with the fix is
enough for the mission's own defects (Operating Tempo, rule 6).

When staging evidence (or any reliable evidence) reveals a new problem, the
first commit that follows must be a checkpoint or mission doc update that names
the problem, records the evidence, and updates the belief state and remaining
error field — without any code fix. The fix commit(s) come second, referencing
the prior documentation.

This ensures that problems can be reviewed independently of any particular
solution, alternative solutions can be considered before committing to an
approach, and other agents and humans can examine the problem record to form
their own judgment.

Exceptions require explicit justification in the commit message, naming why the
problem could not be documented before being fixed.

See [docs/memo-problem-documentation-first.md](memo-problem-documentation-first.md)
for the finding that motivated this invariant.

## Landing Loop

Every platform behavior-changing mission includes:

```text
commit -> push origin main -> monitor CI -> monitor staging deploy
-> verify staging commit identity -> run deployed acceptance proof
```

Do not stop at local tests or an unpushed commit when platform behavior changed.

**Product restore vs platform deploy (pre-flight for the self-development
gate):** once a computer can acceptance-fence restore to a prior event
head, **platform deploy SHA and computer effective identity can diverge on
purpose**. Do not treat a successful product restore as a failed deploy, and do
not "fix" it by pushing `main` forward. Git revert of mission commits remains
the repo rollback path; product restore is a separate forward transaction on the
computer's event chain. Health/identity reporting must eventually join event
head + CodeRef + content witness + route — not SHA alone — before restore is
routine; that tooling cutover is a completion obligation of the
self-development gate, not a reason to skip the Landing Loop for platform
source changes. When a goal file's `finish.completion_cutover` includes
runtime-bearing items (survivor/detector replace, owner-reachable restore
surface, ops identity), those items re-enter this Landing Loop before
`goal.complete` — docs-only cutover items do not.

Docs-only commits are different. The full CI/deploy workflow intentionally
ignores `docs/**` and top-level `*.md`; do not weaken those filters to force a
full CI or staging deploy path for docs-only changes. Docs-only pushes and pull
requests should run the report-only docs truth checker workflow instead.

Owner, 2026-11-12: "we should make the skills folder part of docs only. Even
though we have scripts in it, we don't need to run CI if we edit a skill or a
script. Same for the scripts folder in general." Four commits that only edited
`skills/throughline` text each ran full CI and a staging deploy that restarted
host services. Docs-like now also covers `skills/` (except Go files) and
developer-side `scripts/`. A script that CI runs, a nix module or flake reads,
or a deploy program runs is not developer-side and keeps triggering; the list
is `.github/scripts/ci-docs-like-paths`, and `ci-impact-classify-test` fails
when a script named in `nix/`, `flake.nix` or `.github/` is missing from it. On
main the plan base is the live staging commit, so a skipped path stays in the
diff of the next run that does deploy.

## Worktree Hygiene

Before handing off or stopping a mission, run `git status --short` and classify
every dirty path as intentional source, durable documentation/evidence,
temporary proof output, generated artifact, or unrelated WIP.

Do not leave untracked scratch files in the repo. Temporary Playwright probes
may use `*.tmp.spec.js` while investigating, but before stopping they must be
deleted, moved outside the repo, or promoted to a normal tracked `*.spec.js`
with a clear regression purpose.

If unrelated WIP is already present, preserve it explicitly instead of mixing it
into the current mission commit. Use a named stash or a separate branch/commit,
and report the recovery handle.

## Git And Staging

GitHub `origin/main` is the source of truth for tracked deployed files. Do not
edit tracked files directly on Node B as a source/config shortcut.

If a behavior-changing commit is pushed:

1. Monitor the GitHub Actions run for that SHA.
2. Confirm Node B deploy/health reports that SHA or deployed commit.
3. Run the relevant deployed Playwright/API acceptance proof against `choir.news`.
4. Record evidence in the final report.

## Testing

- Never write unit tests after you write code.
- Highly prefer E2E tests as the sole testing mechanism. Use them to verify
  complex features work. At the end of E2E tests, produce a verifiable and
  repeatable artifact.
- If you must test a system in isolation, first write down all the ways it
  could fail, then write the code.

## Goal-Station Handoff

The `/goal` string goes stale the moment a station closes. After every
mission terminal receipt — land, close, or supersedure — **drop the landed
goal and set the next mission's goal** before stopping: update
`docs/definitions/choir-campaign.md` (historically `docs/archive/ACTIVE.md` / `mission-graph.yaml`), and author the next
station's throughline `/goal` file. Delete superseded draft `/goal` files
outright (a stale draft is not a receipt — keep landed receipts and
in-flight candidates only). Never leave `docs/definitions/choir-campaign.md` /
`docs/definitions/` (historically `docs/archive/ACTIVE.md` / `mission-graph.yaml`) pointing at a `blocked`
draft whose `start.source` anchors a pre-landing ref.

## Safety

Assume the worktree may contain user or other-agent changes. Do not revert
unrelated changes. Avoid destructive commands unless the user explicitly asked
for them.

Use disposable guest-local capsules inside the stable computer for risky
mutation. Failed capsules should leave diagnostics, retained events, rollback
refs, and next safe probes. Never use a candidate/worker VM as a
self-development candidate of its parent; self-development candidates are
capsules. A **forked computer** (owner-ratified 2026-10-01) is different: a new
sibling computer with its own ComputerID, event chain, and freshly minted
identity material, linked to a parent checkpoint by lineage. Forks may serve
experiments and fleets, but only once fork re-keying and isolation have landed.
Their results return to any other computer only through publication and
adoption, never by direct merge.

## Final Evidence

A final report for behavior-changing missions should name:

- pushed commit SHA;
- CI run and deploy status;
- staging health/build identity;
- deployed acceptance command and result;
- accepted trajectory/run/acceptance ids;
- acceptance level reached;
- verifier contracts and evidence refs;
- rollback refs;
- mutation class and protected surfaces touched;
- heresy delta: `discovered`, `introduced`, `repaired`;
- conjecture delta and human-learning digest;
- residual risks and the next realism axis.

- 2026-11-10 (owner): "from now on we don't use Exa at all for ordinary search. We remove it as an ordinary search provider, and we just use it for the podcast stuff." The Exa provider is deleted from the gateway; EXA_API_KEY is no longer deployed to the gateway and is reserved for a future podcast-search feature.

### Jev: one call, as many questions as possible (owner, 2026-11-15)

The owner, on reading that a repair had made intake's Jev calls run
concurrently: "jev should run as many questions *in the same call* as
possible. not multiple calls to the jev api. not concurrently or
sequentially. thats the whole point of how it works. this should be
documented and implemented. ive been insistent". Earlier the same night:
"jev isnt supposed to be serial. the point is to use the same large context
for many questions, not call it in sequence with the same context". The lead
had read the 2026-11-12 ruling as "do not serialize" and let a builder
answer it with concurrency. The rule is about the number of calls: one
large context, every question in it, and a second call only where a vendor
limit forces one.

## Late-November & Early-December 2026 Rulings (distilled from retired `docs/inbox.md`)

Between 2026-11-26 and 2026-12-02, durable owner direction was captured in a planning-session scratchpad (`docs/inbox.md`, retired 2026-12-16). Its strategic plan was absorbed into [docs/big-picture.md](big-picture.md) and [the campaign](definitions/choir-campaign.md); the durable operating quotes below remain here:

- **Docs consolidation & SDLC streamlining (2026-11-26):** *"The problem record is somewhat useful if verbose, and probably could be improved upon rather than scrapped. While the key issue is I think that we have too many, and conflicting, theory, architecture, and planning docs, and should consolidate those. And also streamline the sdlc significantly."*
- **Accumulation, filtering, trust vs. lessons, and realistic harnesses (2026-11-27):** *"thinking functionally, it should be fine that we accumulate docs, if we have the right way to filter them"*; *"the separation of lesson and trust was the whole idea i was ruminating on. its very deep. but trust gets miscalibrated and it stops learning. as trust governs your ways of perception"*; *"'always read set' is implying more control over the agent and the harness than we can safely. need to recalibrate to actually existing agents, external agents like claude code, and the yaegi rlm repl design of choir desks"*; *"the campaign is our world model... the missions get predicted as goal docs, and execution scores the prediction. analysis of this yields a lesson"*; *"we need to do better at completing missions. its easy for me to request something, much harder to land. so we make landing easier, and we make follow through and expectations setting easier and more accurate."*
- **Independent review & GitHub Actions backup/PR posture (2026-11-27):** *"I like having one or more different providers agents reviewing code, with at least 2 for security relevant stuff"*; *"DeepSeek via Opencode in omp is the other review seat"*; *"How can we use GitHub actions more tho? Maybe we do want prs after all?"* and *"while it's awesome as free compute (up to its limits) it's only like 98% available so we do need backup system"*.
- **No cloud voice & App Store niche strategy (2026-11-27):** *"One commitment is to not use cloud based voice models. No eleven labs or OpenAI/gemini live voice. It's just not economical."*; *"Apple approved it! They wouldn't have approved an autoputer app, since no OS or App Store or app generator is allowed technically in the App Store. An automated news app is"* (submissions as real weekly feature steps).
- **Platform VMs, two vaults, Mike, and infrastructure order (2026-11-27 / 2026-11-28 / 2026-12-01):** *"we should upgrade the platform so that in addition to running choir VMs, we can run arbitrary VMs inside the choir platform, including builder and lander, or utilities like podcast transcription or whatever"*; *"we need two vaults"* (platform secrets + people's credentials); *"The long term Mike design is as an appagent inside a choir computer"*; *"I'm looking to get the infrastructure changes (eg node a as choir infra; mike and builder/lander as a vm) happening after exact, before we return into fixes and feature for autoradio"*; *"Yes multihost goes before app work"* (2026-12-02).
- **One plan & clearing closed missions into the semantic changelog (2026-12-01):** *"Yes, we should make the big picture replace active.md, the mission graph, and campaign reflect the standing metamission. And we will revise the big picture ofc."*; *"For the open missions, we have done much of them already. They should be audited, updated with current status, superseded, and cleared from campaign so they go into changelog."*
- **Exact shared code & native security boundary (`Security > dev velocity`) (2026-12-01):** *"The rule isn't about voice qua voice but about making everything that can be shared code in exact shared. As much exact as possible. Obviously shared code is preferred as it enables multiplatform upgrades. The mail encryption issue is that android sandboxing sucks so we do need to protect data with native code... it's not voice that's the constraint but general nonfunctional requirements. (Security > dev velocity)"*
- **Owner alerts & desktop monitoring rewrite (2026-12-01):** *"Emailing me for notifications is something we can do now. App notifications in the next iOS app build (later this week). A status page is good too, but I'd rather it integrated into an app in my choir desktop. One of our tasks is to rewrite the monitoring apps in the choir desktop. We have 2 and they both suck."*
- **GitHub Actions by default on lanes & multi-host zero-downtime deploys (2026-12-01 / 2026-12-02):** *"I don't want GitHub actions behind a flag. It should be default as much as possible. Can we get it working for non-main branches too?"*; *"maybe we should accelerate multi host, both additional server hosts and also Mac workstation host. Since this will enable zero downtime deployments"*; Node A: *"Site now, independent later. I think ultimate design splits host out from VMs."* and *"we can move the running VMs from node b to node a without service disruption."*

## Paper Health Gate And P0 Deploy Interrupt (owner, 2026-12-21)

Owner direction recorded 2026-12-21 (relayed by the orchestrating agent after
the owner pointed out that the 2026-12-21 paper outage had gone unnoticed):
"check live paper health after every deploy and before starting any new
feature wave; on failure interrupt feature work as P0 and do not resume until
recovery is proved."

On 2026-12-21 two defects deployed back-to-back: `cb4a68cc4` stopped live
publishing for more than two hours, and `da886f7dd` (specifically
`worldmachine.detectEmergentBeatsIndexed`) triggered four 7.7 GiB kernel OOM
kills and 10-minute `store_stalled` lockups. Neither was noticed until the
owner pointed it out. Two gaps let that happen:

- `scripts/paper-liveness-probe.py` only checked gateway inference lines and
  exited `0` without wiring into `scripts/node-b-host-alerts`, so it never
  mailed the owner and never checked VM OOM kills, `/health`
  `store_stalled`/unreachable, critical persistent disk, or public front-page
  publish freshness.
- Autonomous `/goal` waves kept deploying new features without checking live
  staging/paper health between waves or interrupting on a broken deploy as P0.

The standing rule is therefore: `scripts/check-live-paper-health` runs after
every deploy (and after the minute-7 sweep when guest runtime changed) and
before starting any new feature wave. A failing result (`P0 BROKEN: ...`) is
a P0: stop feature waves immediately, profile the live Paper VM, fix or revert,
deploy, and prove recovery before resuming feature work. The probe now emits
anchored `PAPER-HEALTH-ALERT`/`PAPER-HEALTH-OK` lines for `oom_kill`,
`publish_stale`, `health_unhealthy`, `disk_critical` and `inference_quiet`,
and `scripts/node-b-host-alerts` mails one alert, a 24 h reminder while open,
and one recovery mail on the observed `PAPER-HEALTH-OK`.

## Architectural Principles (owner, 2026-12-20)

These are the owner's architectural principles of 2026-12-20, dated here so
they sit beside the earlier rulings without erasing them. This section revised
the earlier 2026-11-27 statement that a chatbot was "not something to put
inside the web desktop or Autoradio." Strategic context is in
[docs/big-picture.md](big-picture.md#architectural-principles-owner-2026-12-20).

1. **Textures ARE Exact.** Markdown ("Gruber markdown gray") is done.
   Textures are not static Markdown or chat-shaped verbose explainer widgets
   ("grade inflation"). **Textures ARE Exact**: compiled native interactive
   editorial documents with strong typographic/design defaults, authored and
   maintained by Go RLM/Yaegi desks and beats.

2. **Desks, beats and sub-beats are all RLMs.** Double down on the Go RLM +
   Yaegi system (`internal/yaegikernel`, `internal/agentcore/rlm_reduce.go`)
   and run self-analysis on it. Desks (custodian RLMs) and beats/sub-beats
   (scoped editorial RLMs) share one recursive RLM substrate.

3. **Product sequence and deferral of onboarding.** The sequence is
   **Autoputer → Autopaper → Autoradio → Autocapital**. Onboarding waits until
   after the core systems and the pricing/credit logics. Getting Autoradio
   solid is the proof positive. **Autocapital** — compute credits for users who
   self-serve or contribute their own models or devices for service computing,
   matched by credits to source content providers — is the next major unlock.

4. **Shared thin-client voice pipeline as an architectural invariant.**
   Serving the voice model pipeline (TTS/STT/speech) for thin and low-RAM
   clients (weak Androids, 512 MB devices such as Kobo, web) is a permanent
   architectural invariant and a direct on-ramp for Autocapital compute
   credits. It is our own pipeline, not the third-party cloud voice models
   refused on 2026-11-27.

5. **Autoradio UX primitives are multi-dimensional content, not a card stack.**
   - Retire the uniform card-stack / Tinder-swiping metaphor. Every content
     type gets its own sections arranged by its own logic.
   - **Gzhel separators** signify horizontal swiping changing semantics:
     swiping left/right on a section shows more content or responds to content;
     tab-viewed pairs such as Up Next / Heard become snappy horizontal
     scroll/swipe.
   - **Simplex button** opens a menu, preserving the math-hop Simplex aesthetic.
   - **Prompt / text input bar** unfolds to full screen on focus as the
     manual-mode **chatbot**: targeted edits, commentary development, file
     upload, `/skill-macros`, menus, both dictation and live voice as in
     `/Dev/scripta`.
   - **Learned reprompt policy:** the prompt bar placeholder (currently
     `"Ask about this page"`) is a learned per-user reprompt policy, and may
     intentionally be empty.
   - **Local <2B + Autoradio Cloud Desk → multi-agent and hybrid-encrypted
     Matrix chat:** loop the Autoradio cloud desk behind the <2B on-device
     model for full context; generalize the chat box to address individual
     desks/agents and human users over the hybrid-encrypted Matrix chat
     protocol already added to the repo (`nix/services/matrix-*.nix`),
     **re-unifying Scripta as a client of Choir**.
