# The front's prominence is nearly constant, so it does not rank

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
| Placement: does the value order anything | no, see below |

- The 0.475 row is at revision 4, 1.3 h old, on three sources. All 200 rows are
  at revision 2 or more, so the revision part of the claim tested nothing.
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
  arriving after the write count, so almost none can.
- No feedback to the page. The score is stored in the version manifest
  (`internal/platform/publication_front.go`); the importance scorer copies it
  and does not recompute it. A later version writes new forecasts that
  supersede the old, so observed counts start again at zero.
- Settlement denominator. `SettleDueForecasts` skips superseded forecasts, so a
  story revised inside a horizon is never scored at it: the denominator is
  stories left unrevised. Wiring dates from Dec 21-22, so no 7 d or 30 d
  forecast can have settled yet.
- Calibration cannot learn from the default. At 0.5 the Brier score is 0.25
  whether the forecast is met or lapsed, hence exactly 0.95 and 0.475.
- Beat feedback runs the other way only. A beat value forecast needs a story at
  prominence 0.25 or more (`DefaultBeatValueMinProminence`), which the default
  always meets, so that leg tests only that a scored story exists. Nothing in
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
- **Possible indirect path, not verified.** `ProminenceCheck` excludes
  owner-private and Choir-desk sources but has no search-discovered filter. If
  search-fetched captures become world-machine sources, Choir's own search can
  mark a forecast "met". Settle it by counting met prominence forecasts whose
  witness is search-discovered.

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
