# The front's prominence is nearly constant

Status: open. Record only; no runtime change. First written 2026-12-27T01:05Z,
before the cause was settled and before the new measurement below.

## Initial observation (unexplained)

Lead, `GET https://choir.news/api/platform/publications/front?limit=100`, no
cursor, raw `stories` array, literal `prominence` field: 98 of 100 rows are
exactly 0.5, one is 0.475, one has no field. In the first 30 rows all 30 have
the field and 29 are 0.5.

## Evidence so far

- Earlier readings are of different things and must not be compared as one
  series. `docs/changes/2026-12-22-wm-prominence-front-loop-and-newsroom-sweep-fix.md`
  targets presence; its claim
  (`20261222T0745Z-wm-prominence-reaches-front-and-sweep-recovers`) settled on
  12 of 30 stories carrying 0.5, up from 0 of 100;
  `docs/current-architecture.md` (Dec 25) says only that 29 of 30 carry it.
- Staging served commit `8f683c6b1f` (response header `x-choir-build-commit`,
  `/health`). The source read for this record is `e3ad8eaa15`. Guest runtimes
  emit the score; their build was not read.

## Hypothesis (static reading, not yet confirmed)

A write that declares no `prominence_horizons` is given 0.5 at 1 h, 24 h, 7 d
and 30 d (`wmBuildProminenceItems`). The score is read at publication, moments
later, when no later source can have arrived, so it is the weighted mean of the
emitted probabilities: 0.5. A republished story with a settled 0.5 forecast is
damped by `1 - 0.2 * 0.25 = 0.95`, giving 0.475.

## Belief and remaining error

Belief: probably right. Not established: whether agents never declare horizons,
or declare 0.5; whether the live guests run this source; how much of the order
a reader sees would change if the field were informative; whether any
alternative predictor is better.

# Findings (after the record and claim were committed)

The sections above are commit `b368bff974`, kept as first written. That commit
is local, so the claim was not on main before its evidence, as
`docs/calibration/claims/README.md` requires.

## Measurement

Two public GETs, 2026-12-27 about 01:04Z: the first page (`limit=100`, updated
19:55Z to 00:41Z, 4.8 h) and the next cursor page (16:20Z to 19:55Z, 3.6 h).
Titles and text were not analysed beyond the page's demotion rule.

Four things that are not one another:

| Question | Result |
| --- | --- |
| Coverage: rows with the field | 199 of 200 |
| Concentration | 198 at 0.5, 1 at 0.475, no other value |
| Calibration against outcomes | not measured; no settlement is public |
| Placement | no effect observed in the two sampled top 30s; see below |

- The 0.475 row is at revision 4, 1.3 h old, on three sources. Among the 200
  newest-updated rows, 199 carry the field and all sampled rows are at revision
  2 or more, so the revision part of the claim tested nothing and this sample
  proves no new-story coverage.
- Ranking the first page with every value replaced by 0.5 keeps the same top 30
  (28 of 30 in the same position, same lead). Page two: identical.
- What orders the page instead: of 100 rows, 93 cite two sources, 7 three, 41
  are under 150 words and 13 are demoted as promotional. All 7 three-source
  rows are in the top 30. At a 24 h half-life a two-source story (0.75) needs
  about 10 h of age advantage to pass a three-source one (1.0); the page a
  reader ranks spans 3.5 h.
- The API's order (newest first) is not the displayed order: the two top 30s
  share 17 (19 on page two). Dropping the depth factor also changes 13 of 30.

## How the value is made (source at `e3ad8eaa15`; static reading)

- Predictor. Only the writer's declared probability per horizon, or the 0.5
  default (`internal/agentcore/wm_bundle.go`, `wmBuildProminenceItems`). The one
  agent-facing mention found under `internal/` is the key name `prominence_horizons` in the
  `Write` help (`internal/yaegikernel/surface.go`): no fields, meaning or
  outcome.
- Label. With no `range_min`, "met" is at least one later external source
  mentioning any of the story's topical entities (`ProminenceCheck`). That is
  "these names appear again", not "this story matters". Outlet independence is
  not counted. A `range_min` above 1 also lifts the score, and an unsettled
  source *count* is compared with a *probability* to make "surprise".
- Emission and reading. `RecordTextureWriteProminence` writes the forecasts
  just before publication; the score is read for that publication. Only sources
  arriving after the write count, so few can (see the second pass).
- No feedback to the page. The score is stored in the version manifest
  (`internal/platform/publication_front.go`); the importance scorer copies it
  and does not recompute it. A later version writes new forecasts that
  supersede the old, so observed counts start again at zero.
- Settlement denominator. `SettleDueForecasts` skips superseded forecasts, so a
  story revised inside a horizon is never scored at it: the denominator is
  stories left unrevised. Wiring dates from Dec 21-22, so no 7 d or 30 d
  forecast can have settled yet.
- One forecast's score cannot learn from the default. At 0.5 the Brier score
  is 0.25 whether met or lapsed, hence the 0.95 factor and 0.475. Aggregated
  outcomes can still give a base rate, which a later forecast could use.
- Beat feedback runs the other way only. A beat value forecast needs a story at
  prominence 0.25 or more (`DefaultBeatValueMinProminence`), which any freshly
  scored default meets, so there the leg tests little more than that a scored
  story exists. Nothing in
  `StoryProminenceScore` reads a beat's outcome.
- Who ranks what. The web ranks its first 60 rows
  (`FRONT_FIRST_PAGE_SIZE`), the phone asks for 100, the digest 60. The web adds
  a per-reader section lift. Older pages are appended unranked. At the observed
  rate the web's ranked set is the last 3.5 h: no score, however good, keeps a
  morning's story in it.

## Does the search `learning_record` feed prominence?

The terminal audit reports 243 "sufficient" searches against 121 open/feed in
its second window (not re-measured here). Success is recorded when the search
has fetched, before any membership
(`internal/agentcore/capture_router.go`, `performCorroborationSearch`;
`corroborationSearchSatisfied` counts outlets found).

- **No direct path to the score.** `StoryProminenceScore` reads world-machine
  claim events, settlements and sources. No file in `internal/worldmachine`,
  the front, the rank or publication reads a `LearningRecord`.
- **What it does feed.** `applyOutcome` counts it into `SearchOK` or
  `LeadSearchOK` (`learning_record.go`), which set the router's probability
  that a search will succeed, hence whether it searches. That can change which
  stories exist, not the value of one once written.
- **Indirect path, confirmed statically (second pass).** `ProminenceCheck` excludes
  owner-private and Choir-desk sources but has no search-discovered filter, so
  Choir's own search can mark a forecast "met". How often it has is unknown.

243 against 121 is not by itself a failure rate, and nothing here shows that it
changed any prominence or any order.

## Strongest quality fix (proposed, not built)

Make the writer's forecast a real one, in the same `Write` call: tell it the
fields and a countable outcome (for example, at least k further independent
outlets on this story within 24 h), require the declaration, and keep default
rows out of calibration and the beat leg. No extra model call and no rank
constant changes. Omitting the field for defaults is not the fix: below half
coverage the page falls back to a rank with no depth factor and no
promotional demotion.

Falsifier, fixed before building: on the first 100 rows published after the
change, fewer than half differ from 0.5 or 0.475; or, once at least 100 24 h
forecasts have settled, their Brier score is no better than predicting their
own base rate. A count of later independent outlets measured without the model
is the comparator.

Risks: writers may declare one habitual number; the prompt change can cause
refused writes; "independent outlet" needs the lineage traversal, not the
current entity match; a score read at publication is still only a prior; the
survivor denominator biases calibration until superseded forecasts are scored.

Needed for it to matter, and separate: the ranked set must cover about a day,
and a score must be able to move after publication.

## Remaining error

- No run ledger or world-machine event was read. That writers declare no
  horizons is inferred from 199 values; declaring 0.5 would look the same.
- Guest runtime builds were not read. Host source is the same for the paths
  cited: staging `8f683c6b1f` differs from `e3ad8eaa15` there only in a test.
- No settled forecast counts or base rate. The next step is an aggregate
  read on the Paper: forecasts by horizon, met, lapsed, superseded unsettled,
  and how many carried the default.
- Nothing shows that a different order would be a better one to a reader.
- No code was run or tested; execution belongs to lane CI.

# Second pass: host aggregates (2026-12-27, about 01:10Z)

Read only over one `ssh node-b` at a time: read-only transactions with a
statement timeout, the host scores file, and the Paper's retained console. No
write. This section corrects the sections above where they differ.

## Release

`scripts/check-live-paper-health`: OK; staging `8f683c6b1f53` equals the Paper's.
The cited source differs from `e3ad8eaa15` only in a test.

## Values beyond the sample

`front-importance/scores.json` observed 2026-12-27T01:09Z is the host's
rolling 14-day classifier cache: 3,990 unique publication IDs with `scored_at`
from Dec 13 to Dec 27 across releases, newest 100 polled every 10 min.
`scored_at` is not publication time. The cache attaches over the manifest's own
value when the row's `prominence` is non-nil: 2,499 rows lack the field and
1,491 have it.

| Value | Scored rows |
| --- | --- |
| 0.5 | 1,448 |
| 0.475 | 28 |
| any other | 15 (11 below 0.5, 4 above) |

So 1,476 of 1,491 (99.0%) are the two default-shaped values, and the sampled
100% is not universal. Rows without the field are unknown, not zero: 11 of
625 were missing on Dec 26 (not 624), down from most of those scored on Dec 22;
"scored" is the scorer's time, not the story's. Only a non-nil row prominence
overrides the manifest, so a newer manifest value may stay behind an earlier
cached value (static hypothesis, not demonstrated). No extra scans were run to
infer new-story coverage; the 199/200 newest-updated sample (all revision 2 or
more) proves none.

Explicit and fallback **cannot be told apart** from a value. A declared 0.5
looks like the default, and a non-default value need not be declared: one is
exactly `0.5 + 0.08 * ln(1.5)`, the lift for one arrival, and six are 0.4275,
which a default ladder with a lapsed 1 h forecast gives
(`(0.2 * 0.25 + 0.8 * 0.5) * 0.95`) and so would some declarations. Neither is
proof of what happened to those rows.

## A measurement that measured nothing

A first query found no `prominence` in one-in-ten sampled manifests since
Dec 21. That is **not zero**: manifest bodies are stored by `body_ref`, not in
the database column (500 of the newest 500), and the blobs were not read.

## Settlements: missing, not zero

| Asked for | State |
| --- | --- |
| Forecasts by horizon | not observable |
| Met, lapsed (the only non-met verdict), superseded unsettled | not observable |
| Settlement sample, base rate, Brier | not computable |
| Met by a search-discovered witness | not observable |
| Beat value outcomes | not observable |

Blocker: the Paper's world machine is in the guest's own `state.db`. The routes
that read it (`/api/worldmachine/tree`, `/beats`) need the Paper owner's
session, none returns settlement aggregates, and the sweep logs no counts.
Forging the guest's owner header or opening the live disk image was not done.
The retained console (5.25 h) has 35 emergent-beat sweep lines, no beat
lifecycle change line and no sweep error; that says nothing about settlements.

## Own search can settle (static)

A new page read by the router goes through `HostEgress`, whose `OnCaptured`
also calls `ingestCapturesWorldMachine` (`internal/agentcore/tool_profiles.go`).
The source is labelled `world_untrusted` with no desk id, so `ProminenceCheck`
and the beat value check count it if it mentions the entities after the
forecast. No live instance was observed.

## Next intervention (not built)

Count before changing what is scored. In the horizon sweep, which already holds
the snapshot, log one aggregate line per pass: per horizon, met, lapsed,
superseded unsettled and pending; each split by default and declared; and met
by a search-discovered witness. Tag new default forecasts at emission so the
split is real, and carry the search mark onto the source. No rank, score, model
call or prompt changes. Mutation class orange; rollback: revert.

- Falsifier for the counter: two passes after deploy, the line is absent or its
  buckets do not sum to the forecasts in the snapshot.
- Decision it enables, fixed now: with at least 100 settled default 24 h
  forecasts, a met rate above 0.9 or below 0.1 says "any mention" cannot
  separate stories, and the outcome is redefined before writers are asked to
  declare. Any search witness among the met is excluded from the outcome.
- Risk: survivors only (superseded are unsettled), so the base rate describes
  unrevised stories, not all stories.

The declared-forecast fix above comes after this, not before.

## Limits of the claim

Separately from its result (claim
`20261227T0106Z-front-prominence-is-the-default`, settled and not edited): its
second part was vacuous, since every sampled row was at revision 2 or more; and
it was committed only locally, so it was not on main before its evidence.

# Delta: the scorer can read its own cached score back (2026-12-27T01:15Z)

Static reading at `3809adb708`; no code run, no live call. Unconfirmed until
lane CI runs the probe (claim
`20261227T0115Z-front-prominence-cache-self-feed`).

## Route

1. `frontRow` takes `prominence` from the latest version's manifest
   (`internal/platform/publication_front.go:698`).
2. `ListFrontStoriesInSection` then calls `attachFrontImportance` (`:351`,
   `:479` for a section), which overwrites it, by publication id and without
   comparing revisions, whenever the `scores.json` row carries a value
   (`publication_front_importance.go:246`).
3. The scorer's input is that same route
   (`/internal/platform/publications/front`, `guest_reach.go:97`).
4. `applyStoryProminence` copies the served value onto the row it writes
   (`internal/frontimportance/scorer.go:141`), labelled with the new revision.

## Problem and remaining error

Once a publication has a cached value, a later revision's manifest value
appears unable to reach the front or the cache while the row survives. The
existing importance test expects an older revision's row to be served until
the scorer rescores it; rescoring would not replace the value, because the
scorer reads the overlay.

This corrects the reading above that "the importance scorer copies" the
manifest score: it copies the served score, which may be an earlier one. So
the host `scores.json` counts above are counts of cached values, not
necessarily of current manifest values.

Separately, when a new revision has no value, the scorer keeps an older valid
one by design (`applyStoryProminence`). Which value an absent score should show
is **not decided here**. A cache row has no field that says where its value came
from, so carried and declared cannot be told apart.

**Live occurrence is unconfirmed.** No paired raw manifest and served row
exists in the public samples or the host aggregates above. Nothing shows that
this loop produced any observed 0.5.

# Correction: scorer input reads the current manifest (2026-12-27T01:44Z)

Context: lane `paper-front-prominence-evidence`, before the correction commit at
`2da9cc44b59f8556aa07854e7e9fa1e4fd535922`. CI run 52036920357 job 160898245058
reproduced `TestProminenceCacheAcrossRevisions/cached/distinct`: revision 2's
manifest declares 0.3, but after rescoring the cache row and the served front
still showed 0.8. This settles claim
`20261227T0115Z-front-prominence-cache-self-feed` true.

Class: orange (runtime behavior in the host scorer and its internal front
route); rollback: revert the correction commit.

Scope:

- The host front-importance scorer asks corpusd's internal front route with an
  internal-only opt-out header (`X-Choir-Front-Manifest-Only: 1`) that skips
  the scores-file overlay. Its input is the latest version manifest's current
  prominence, independent of any prior cache or overlay row.
- The public front overlay contract is unchanged: a scores row still replaces
  the manifest value by publication id regardless of revision until the scorer
  rewrites it, and public wire shapes are unchanged. The render record still
  observes public requests, not the scorer's manifest-only read.
- A same-revision cache row whose classifier fields are already current asks no
  Jev questions; its prominence is still repaired from an explicit current
  manifest value, including explicit 0. The scorer makes no additional Jev call
  for this.
- Explicit 0 is a present value, not absence: pointer presence distinguishes
  it from an omitted field through the route, scores file and overlay.
- Existing absence policy is kept and tested: an absent (nil) incoming
  prominence preserves an existing valid score on a row that is kept, deferred
  or failed; a fresh row with absent incoming has no score; an invalid incoming
  value preserves an existing valid score and an invalid existing value is
  dropped. A rescored new revision with absent manifest has no carried old
  overlay value (matching the no-overlay loop); which value an absent new
  revision should show remains undecided and unmeasured.

Not changed: Jev calls or prompts, front-rank formula or order, shrink knobs,
public wire shape, horizon sweep, measurement counters, or the policy for
absent values. Not proved live: only lane CI can execute the new tests; this
correction is static until then.

# Third pass: sweep-side counter (in lane paper-front-sweep-measurement, 2026-12-27)

The count below is built in the measurement lane and not deployed or read on
the Paper yet. It answers the "Next intervention" request without changing
scoring, ranking, prompts or settlement: the existing five-minute horizon sweep
computes one pre-settle snapshot aggregate from the snapshot it already holds.
`scope=pre_settle_snapshot` keeps per-sweep counts distinct from
`transitions_settled_this_call`; the transition count covers prominence
settlements only, and every measured prominence forecast is in exactly one
status (pending, met, lapsed, or superseded unsettled) and one value-provenance
bucket. Status counts include a forecast that this same pass settles as still
pending; the transition is counted separately, never added to a bucket.

Emitted defaults and declared horizons get a provenance tag at emission
(`prominence_value:default` / `prominence_value:declared`); existing events
have no tag and stay `missing`, while conflicting or unrecognised tags are
`unknown`. No value is inferred from probability 0.5. Capture ingest carries
only explicit router marks onto the source: `search_provenance_unknown=true`
wins over `search_discovered` true or false, and absent metadata or
`search_provenance_known` alone invents no mark, so independence is never
inferred from missing search metadata. Historical met outcome witness class
stays `unknown`: settlement stores only the earliest witness, and the aggregate
does not re-observe historical forecasts or build a source index. A separate
`met_transitions` breakdown for measured met transitions this sweep reuses the
existing settlement-time matching traversal (never a second scan): all matched
sources search-marked is `own_search_only`, all explicitly non-search is
`non_search` (not a claim of independent publisher), and mixed/incomplete/
absent provenance is `unknown`. Owner-private and sealed events are excluded
from measurement and transition counts while private settlements still occur
unchanged, and transitions use the existing due-selection traversal.

Explicit denominators are emitted: observed non-private, non-sealed story documents with a
Texture revision event in this snapshot (`observed_texture_stories`, not the
host scores cache or platform publication table), measured forecast events
(`forecasts`), and settled forecast events (`settled`). The denominator key was
renamed exactly from `published_stories` to `observed_texture_stories`; claim
`20261227T0119Z-prominence-sweep-aggregate-sums` is preserved verbatim and not
retroactively settled (its criterion names the old key), and corrected claim
`20261227T0151Z-prominence-sweep-aggregate-corrected` was precommitted before
execution. Current producers never emit explicit `search_discovered=false`, so
zero `non_search` transition witnesses is not evidence that non-search
witnesses are absent; natural/unmarked sources stay unknown. A sealed event
cannot persist a cleartext Claim payload, so a valid persisted sealed event is
not `IsProminenceEvent`; the measurement predicate excludes sealed even for a
synthetic in-memory prominence event. Coverage of new stories
is emitted only after the first observed provenance-tagged forecast; before
that it prints `unknown`, not zero, and its window starts at that first tagged
forecast time in the snapshot, not at a deploy time. No raw IDs or text are
logged.

Limits: this is a static lane build with tests written first; lane CI execution
and two live deployed sweep passes are still owed, so no live counts exist
here. There is no new source/index pass or historical re-observation; added
work is one borrowed event traversal, forecast accounting, and source
classification only inside the existing settlement-time matching traversal, with
synthetic high-cardinality/nil-source tests and settlement-parity tests
committed first and no production test-only global. Historical met witness
counts remain unknown rather than claiming exclusivity; new transition witness
classification is only as good as explicit source marks and classifies mixed or
incomplete evidence as unknown. Historical untagged forecasts stay missing and
historical sources without explicit marks stay unknown. The 3,990-row host
cache scope above remains an audit input and is not re-read by this code.

## Deployed observation, December 28 at 13:54 UTC

Three [retained aggregate lines](../evidence/front-sweep-20261228.log)
from Paper on guest 583eee8e7299 show the tagged default count rising from
2,003 to 2,102 to 2,118 **per horizon**. The declared count stays zero.
The last two lines are 11 minutes 41 seconds apart. The 64 additional
forecasts split evenly across four horizons, all tagged default. The
other 14,738 forecasts at the last observation do not carry this default
tag. Do not classify them by their numeric probability.

The producer in internal/agentcore/wm_bundle.go passes declared provenance
only for a nonempty validated list. An empty list emits four forecasts
of 0.5. The cache repair can propagate a different manifest value but
cannot supply an ordering signal when all four start equal. This is
evidence about emitted forecasts, not a join to every public story.

At one hour, 735 tagged defaults had met, 248 lapsed, 57 were pending
and 1,078 had been superseded. At 24 hours those counts were 237, 17,
773 and 1,091. A rate computed on settled cases alone would omit most
of the latter population. At 13:42, six of 103 newly met transitions
had only own-search witnesses and 97 had unknown provenance. At 13:54
all four were unknown. This cannot establish independent follow-up.
Before fitting a ranking rule, distinguish missing forecast inputs from
missing source attribution and measure supersession by story revision.
