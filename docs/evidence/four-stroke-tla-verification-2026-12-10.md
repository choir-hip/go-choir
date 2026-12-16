# TLA+ verification of the four-stroke machine (2026-12-10, updated 2026-12-16 for K9 WM0)

Standing: built | kind: happened | settled-by: TLC2 v2.19 exhaustive model checks over docs/evidence/four-stroke-tla-2026-12-10/FourStroke.tla on 2026-12-16 (WM0)

Spec file: [FourStroke.tla](four-stroke-tla-2026-12-10/FourStroke.tla). Machine design checked: [world-machine-spec-2026-12-10.md](../design/world-machine-spec-2026-12-10.md).

## 2026-12-16 WM0 Verification Update (closes 2026-12-10 Findings 1 & 2 + exhaustive supersession)

On 2026-12-16, `FourStroke.tla` was updated to match the ratified world-machine spec (`origin/main` `691933046`):
1. **Strict per-source L4 matching** (`SWitness`: the witnessing post-call source itself must mention a joined entity; legacy event-union matching moved behind seeded defect `Variant = "union_l4"`).
2. **Grace-buffered horizon settlement** (`Grace = 1`, `settled[f] \in {"none","met","lapsed"}` stamped once at `clock > hor + Grace`, never overwritten; `Learn(f)` reads `settled[f]`).
3. **R92 forecast supersession** (superseded forecasts stop receiving new source deliveries and horizon wakes, yet still settle silently once after `hor + Grace`).

### Exhaustive unseeded passes (`Variant="ok"`, `GuardL8=TRUE`, TLC2 v2.19, 4 workers)

| run | config | properties checked | result | states generated / distinct | wall time |
|---|---|---|---|---|---|
| `sup_ok` | `SteadyState=TRUE`, 2 forecasts (`{f1,f2}`), 2 sources, 2 events, clock 0..3, `Grace=1`, `Span=1`, `MaxBoots=0` | `TypeOK`, `L2`, `L3_never_both`, `L3_settled_implies_live`, `L3_lesson_matches_verdict`, `L3_settled_stable`, `L4_literal`, `L4_deliveries`, `L4_strict`, `L_sup_no_new_delivery`, `L_sup_no_new_hwake`, `L6_*`, `L7_cause`, `L8`, `L10_*` | **PASS** | 12,793,580 / 2,643,084 (0 queued) | 72 s |
| `boot_chain_ok` | `SteadyState=FALSE`, 1 forecast, 2 sources, 2 events, clock 0..2, `Grace=1`, `MaxBoots=2`, `TrackQuiet=TRUE` | same list + `L6_canboot_only_after_marker` + `L7_chain_bound` | **PASS** | 6,160,140 / 1,355,725 (0 queued) | 23 s |
| `boot_full_ok` | `SteadyState=FALSE`, 1 forecast, 2 sources, 2 events, clock 0..3, `Grace=1`, `MaxBoots=3` | same list + `L6_canboot_only_after_marker` (depth 23) | **PASS** | 96,725,259 / 19,794,401 (0 queued) | 365 s |

### Seeded defects (all 5 must FAIL, all 5 FAILED on their target invariant)

| run | seeded defect | violated invariant | states generated / distinct | wall time |
|---|---|---|---|---|
| `seeded_union_l4` | `Variant="union_l4"` (legacy event-union L4) | `L4_strict` | 5,830 / 2,545 | <1 s |
| `seeded_early` | `Variant="early"` (mark before adopt) | `L6_order` | 3,411 / 1,762 | <1 s |
| `seeded_early_l10` | `Variant="early"` (mark before adopt) | `L10_delivered` | 62,529 / 24,549 | 1 s |
| `seeded_ratchet` | `Variant="ratchet"` (wake at `clock >= hor`) | `L7_cause` | 144 / 109 | <1 s |
| `seeded_self_l8` | `GuardL8=FALSE` (self-delivery to inbox) | `L8` | 3,153 / 1,348 | 1 s |

### Reachability probes (all 4 must be VIOLATED to prove non-vacuity, all 4 VIOLATED)

| probe | scenario proved reachable | states generated / distinct | wall time |
|---|---|---|---|
| `pr_met` | Forecast settles `"met"` after `hor + Grace` | 468,378 / 173,592 | 8 s |
| `pr_lapsed` | Forecast settles `"lapsed"` after `hor + Grace` | 11,407 / 5,178 | 4 s |
| `pr_sup_settled` | Superseded forecast settles cleanly without duplicate wake | 32,745 / 13,941 | 3 s |
| `pr_late_attach` | Timely source attaches late after `settled[f]="lapsed"`, flipping `Met(f)` while `L3_settled_stable` keeps `settled[f]` fixed | 41,676 / 15,084 | 3 s |

### Superseded 2026-12-09 SPINE.v3 lanes audit (WM0)

Checked all four parked 2026-12-09 `SPINE.v3` code lanes on 2026-12-16: none was ever pushed to `origin`; all four exist only as local worktrees under `.lane/trees/` (`paper-contract` `70d1eeb72`, `p1-st2-forecast-fields` `6032d492a`, `p1-st3a-wake-rules` `d3c3c35bb`, `p1-st5-side-tables` `f978a4097`, plus `p0-st4-claims-filter` `55d2965c4` and `p0-st21-resolve-by-target` `63010a73e` whose doc/claim fixes are already accounted for). All four `SPINE.v3` code lanes are superseded by K9 `WM1`–`WM6` due to the six structural incompatibilities listed in `docs/design/world-machine-spec-2026-12-10.md` §5 and will not be merged.

---

## Earlier baseline run (2026-12-09, preserved for history)

Files: `FourStroke.tla` (one module; the seeded defects are `Variant` and `GuardL8` constants),
`gen.sh` (writes a `.cfg`), `run.sh` (one TLC run plus a line in `summary.txt`), `trace.py`
(shortens a TLC trace), `*.cfg`/`*.out` (every run's config and raw output), `traces/` (the
counterexamples, raw and shortened).

## Tooling

`nix shell nixpkgs#tlaplus -c tlc ...` works as reported. TLC2 Version 2.19 of 08 August 2024.
Each run: `nix shell nixpkgs#tlaplus -c tlc -workers 4 -metadir states/<name> -config <name>.cfg FourStroke.tla`
(the exact config of every run is its `.cfg`; `run.sh` and `gen.sh` build them). Symmetry on Src, Fid, Ev.
Deadlock checking off (the machine is allowed to stop).

## Size honesty

The state space is large. The configurations below are **not** the 3-4 sources and clock 0..4 you
asked for; exhaustive runs at that size did not finish (an earlier wider configuration, Src=2, Fid=1, three entity sets, passed about 16M distinct states
without finishing and was stopped). What was exhaustively checked:

| name | sources | forecasts | events ids | clock | boots | horizon choice | exhaustive |
|---|---|---|---|---|---|---|---|
| g2 | 2 | 1 | 2 | 0..2 | 3 | called..called+1 | yes |
| g3 | 2 | 1 | 2 | 0..3 | 3 | called..called+1 | yes |
| sim4 | 3 | 2 | 3 | 0..4 | 3 | called..called+2 | NO: random simulation |

Entity sets a source may mention or a forecast may join: `{s}` or `{c}` only (`Fam`; s = subject,
c = child desk). Entities are p (parent desk), c (child desk), s (subject). Boots are capped at 3
(enough for planned, crash partway, planned again). So a "PASS" below means: no violation in that
whole bounded space. It does not mean the law holds for all sizes. Two forecasts together
(supersession) were only exercised in `sim4`, which is random, so superseding is **not** covered
by any exhaustive run.

## Results, unseeded machine (`Variant="ok"`, `GuardL8=TRUE`)

PASS lines are one TLC run with all listed invariants and the two action properties together.

| run | what | result | states generated / distinct | wall time |
|---|---|---|---|---|
| g2_pass (clock 0..2) | TypeOK L2 L3_never_both L3_never_neither L4_literal L4_deliveries L6_once L6_order L6_canboot_only_after_marker L7_cause L8 L10_window L10_delivered; actions L6_crash_quiet L6_step_needs_marker | **PASS** | 34,353,468 / 6,865,497 | 211 s |
| g3_pass (clock 0..3) | same list | **PASS** | 161,379,579 / 32,264,393 | 749 s |
| g2_chain (clock 0..2, chain counter tracked) | L7_chain_bound | **PASS** | 57,775,965 / 11,915,179 | 253 s |
| sim4 (random, `-simulate num=300000 -depth 120`, killed by a 280 s timeout) | the same invariants plus L7_chain_bound, at 3 sources, 2 forecasts, clock 0..4 | no violation seen in 24,318,981 states checked; **not a proof** | n/a | 280 s |
| f2_strict | **L4_strict** | **FAIL** (see finding 1) | 61,004 / 24,240 at the stop | 2 s |
| f2_stable | **L3_verdict_stable** (action property) | **FAIL** (see finding 2) | 58,800 / 23,430 at the stop | 3 s |

L7_chain_bound was only run at clock 0..2 (g2_chain) because tracking the counter enlarges the space.
The g3 run (clock 0..3) did not track it.

Non-vacuity: `Probe_*` invariants at the foot of the spec are *expected to be violated*, to show the
scenario is reachable: a crash partway after the tree step (`pr_Probe_crashmid`), a completed
window with a held source and a delivery (`pr_Probe_windowDone`), a planned boot after a crash
that completes bootstrap (`pr_Probe_resumeAfterCrash`), a lapsed forecast that woke its author
(`pr_Probe_wakeverdict`). All four were violated, i.e. reachable. The strict-gap trace below also shows a met forecast is reachable.

### Finding 1 (unseeded model): the literal reading of "met" lets a source from before the call take part (L4)

MACHINE.md s4 says a forecast is met by an outcome event that shares its entities, backed by a source
that arrived after the call. An event's entities are the union over *all* its sources. So:

1. t=0: source s1 (mentions c) arrives.
2. t=0: a forecast joining {c} is called, horizon 1.
3. t=1: source s2 (mentions s only) arrives, after the call and inside the span.
4. both are attached to the same event e1 (a capture desk grouping them).

The event's entities are {c, s}. The forecast joins {c}. s2 arrived after the call. The forecast is
**met**, although the only source that mentions c arrived before the call and the only post-call
source never mentions c. L4 as written ("a source that arrives before a forecast's call cannot
meet it") is satisfied in the letter and broken in spirit: the old source supplies the entity,
the new one supplies the date. TLC trace: `traces/f2_strict.compact.txt`, 10 steps. The verdict therefore depends on how the capture desk groups sources. A decision is needed: either the witnessing
source itself must mention a joined entity (my `L4_strict`), or the event's span/entities must be
computed only over post-call sources.

### Finding 2 (unseeded model): the verdict is not stable after the horizon (L3)

L3 as written ("met, or lapses at its horizon; never both, never neither") holds, but only because
`Lapsed` is *defined* as "past the horizon and not met": `L3_never_both` and `L3_never_neither`
pass trivially. The useful reading is that once the horizon has passed the answer does not change,
and that fails. Trace (`traces/f2_stable.compact.txt`, 9 steps): a forecast joining {c}, horizon 1;
source s1 mentioning c arrives at t=1 (inside the span); the clock ticks to 2; the forecast is now
lapsed; only then does the capture desk attach s1 to an event, and the forecast becomes **met**.
(A late `attach` is what the trace shows; `split` and `merge` after the horizon change `backs` too and, by inspection of the definition, can flip it, but TLC stopped at the first violation.) Because the verdict is computed,
not stored, a wake or a lesson issued at the horizon can disagree with the verdict later.
A decision is needed: freeze the verdict (a stored fact at the horizon; this is a stored row, against
"both are computed"), or forbid attach/split/merge of sources inside a forecast's span after
its horizon, or accept that verdicts can change and say so.

## Seeded defects (each must fail, and each does)

### (a) `Variant="early"`: bootstrap matches the window before adoption

Change: `StepMark` no longer waits for `adoptDone`, so the order is tree, mark (`t_ready`), window, then adopt.
- `sa_early_L10delivered` (INVARIANT L10_delivered): **violated**, 70,577 states generated / 28,237 distinct, 4 s.
  Essential steps (`traces/sa_early_L10delivered.compact.txt`): source s1 (mentions c) arrives at t=0;
  a forecast joining {c} is called at t=0 by a not-yet-adopted story (`legacy=TRUE`, tree absent); source s2 (mentions c)
  arrives at t=1; marker written; planned boot; StepTree; **StepMark**; **StepWin(s2)** marks s2 matched,
  but the forecast is held by an un-adopted story so no delivery is made. s2 is matched and never delivered:
  the miss is permanent (matched rows drop out).
- `sa_early_L6order` (INVARIANT L6_order, "marked implies adopted"): **violated**, 3,108 / 1,539, 2 s:
  WriteMarker, BootPlanned, StepTree, StepMark.

### (b) `Variant="ratchet"`: a forecast at its horizon always wakes the author, and a wake issues a new forecast with an immediate horizon

Changes: a horizon wake is allowed at `clock >= horizon` (not only after it has passed); `Run` of a horizon wake replaces the forecast with one whose horizon is the current clock.
- `sb_ratchet_L7cause` (INVARIANT L7_cause, "every wake has a real cause: a horizon wake needs the horizon strictly passed"): **violated** in 7 steps, 7,631 / 3,577, 3 s. Arrive, WriteMarker, BootPlanned, StepTree, Call(horizon = now), HorizonWake at the same instant.
- `sb_ratchet_L7chain` (INVARIANT L7_chain_bound, chain counter tracked): **violated**, 14,123,981 / 4,123,402, 121 s.
  The counter `quiet` counts wakes since the last arrival, clock tick or planned boot; the bound is |Src|x|Fid| + |Fid| + |Desks|
  (5 here). Trace (`traces/sb_ratchet_L7chain.compact.txt`, 15 steps): ... Call(horizon=0), BootPlanned, then
  HorizonWake, Run, HorizonWake, Run, HorizonWake, Run, HorizonWake with no arrival and no tick in between: `quiet` reaches 6 > 5.
  The chain is unbounded in principle (the loop re-issues the same slot); the bound is crossed after 4 wakes in this tiny size.

### (c, extra) `GuardL8=FALSE`: a desk delivering to itself writes an inbox record

- `sc_selfL8` (INVARIANT L8): **violated**, 128,901 / 48,749, 6 s. A forecast authored by the child desk c (the capture desk, which sends deliveries) gets a delivery record from c to c. See assumption A6.

## Law by law

| law | status |
|---|---|
| L1 (computed is a function of stored; replay in any order) | not checked as a property. Everything in s4 is an operator in the spec, never a variable, so it is true by construction; "any order the store allows" would need a replay model, which I did not build. |
| L2 | PASS (g2, g3): every attached source is backed by exactly one event; no `backs` row for an unattached source. Only checks `split` and `merge` as I wrote them (move rows). It cannot find a defect in them; no seeded L2 defect was run. |
| L3 never both / never neither | PASS but near-tautological (finding 2). The stable-verdict reading FAILS. |
| L4 | literal PASS (tautological), delivery check `L4_deliveries` PASS (no delivery for a source arrived at or before the call), strict reading FAILS (finding 1). |
| L5 (scoring changes no stored row) | not expressible as a check: the score is not in the model (no `claim` distribution). True by construction for Met/Lapsed, which are operators. |
| L6 | PASS (g2, g3): crash boot changes no stored relation except the boot counter (`L6_crash_quiet`); a bootstrap step changes state only with `canBoot`, i.e. after a planned boot consumed the marker (`L6_step_needs_marker`); each step executes at most once (`L6_once`, per source for the window); order tree < adopt < mark < window (`L6_order`). The once and order checks are on counters my guards maintain; the check is that the guards are right, and seeded (a) shows `L6_order` can fail. |
| L7 | PASS (g2, g3 for `L7_cause`, g2_chain for the bound), but see "what L7 means here" below. |
| L8 | PASS with the guard; FAILS without it (c). |
| L9 | not expressible: needs outlets, independence and claims, none of which are in the model. |
| bootstrap completeness | PASS (g2, g3): `L10_window` (after bootstrap completes every source held during the empty-tree window is matched) and the stronger `L10_delivered` (every matched source has a delivery for every forecast it is eligible for). Seeded (a) fails the stronger one. |

### What L7 means here

A wake record carries its cause and its time. `L7_cause` checks the *guard*: a source wake follows
a delivery of a source that arrived after the call (enforced by the eligibility test), a horizon wake
needs the horizon strictly passed, a boot wake follows a planned boot. `L7_chain_bound` checks the
counter described above. There is no liveness check; "no reachable cycle" is replaced by the
counter, which can only see a cycle whose length exceeds the bound. The seeded ratchet is found by both.

## Where MACHINE.md is ambiguous or silent, and what I assumed

A1. Strictness of "after the call": a source meets only if `arrived_at > called_at` (strict). Same-tick arrivals do not count.
A2. "Inside its span" means `arrived_at <= horizon`. A forecast's span is `[called, horizon]`.
A3. Which entity set "shares an entity": the event's union over all its sources (literal s4). This produces finding 1.
A4. Who attaches and when: attach, split and merge need the desk tree to exist (the capture desk is in the tree). Sources arrived before the tree stay unattached (held) until after StepTree.
A5. Time of verdict: derived whenever asked. Not stored. This produces finding 2.
A6. Who sends a delivery, and what a desk delivering to itself means. I made the capture desk (the child) the sender of every delivery. L8 then forces a choice for forecasts the capture desk itself authors: with `GuardL8=TRUE` I write the delivery as a local fact (a `dlv` pair, the wake still goes out from the host) with no inbox record. MACHINE.md does not say.
A7. A wake: records of kind wake come from the host. Three causes: a source delivery, a horizon passing (once per forecast, to its author, not superseded), a planned boot (one per desk, only when the tree exists). The horizon wake goes to the author whether the forecast was met or lapsed.
A8. "Held while no tree existed": I defined the window as sources that arrived before `bootstrap:adopted` (SPINE Y1: `t_ready` is the commit of `bootstrap:adopted`), a superset of "arrived while no tree existed". A source arriving after StepTree but before StepMark is also held.
A9. Not-yet-adopted: a forecast called while the tree is absent (`legacy`) is held by a story with no tree row and cannot receive a delivery until `adoptDone`. After adoption, forecasts called later are never `legacy`.
A10. Live matching only runs after `bootstrap:adopted`; before that a source is held (SPINE Y1, F10c).
A11. Restart: a crash boot is a boot with no marker. A marker exists only because the host wrote one; a boot with a marker consumes it and is planned. A crash boot cannot happen while a marker is pending. `canBoot` (permission to run bootstrap steps) is volatile and is cleared by a crash; it is not a stored relation and is excluded from the L6 check. Marker consumption and the epoch are one counter (`boots`).
A12. Each bootstrap step's "id is stored" is modeled by its flag (`tree`, `adoptDone`, `marked`, `windowDone`) and per-source `matched`; reruns skip them. The adoption chunks and window chunks are one step and one source respectively.
A13. `supersede`: a call by the same desk may supersede one of its own earlier, unsuperseded forecasts; a superseded forecast gets no delivery and no horizon wake. MACHINE.md has the word nowhere; it comes from your brief ("whether superseded").
A14. `learn`: a lesson is recorded for a forecast that has had its horizon wake, one lesson per forecast, with its verdict at that time. It has no `claim` and no `cites`; trust, score and `claim` distributions are not modeled.
A15. Cursors: `Run` consumes a record and moves a cursor. In the unseeded variants `Run` is disabled (a consumption changes nothing any law talks about, and it multiplied the state space). It is enabled only in the ratchet variant, where it carries the replacement forecast.
A16. `arrive` mentions: a source mentions exactly one of `{s}`, `{c}` (see `Fam`). No source mentions the parent desk p; p still authors forecasts.
A17. Events (`Ev`) are identifiers drawn from a fixed pool; "new event" means an id with no rows; an event with no rows ceases to exist. An event's span is defined (`EvSpan`) but no property depends on it other than the arrival-time test on single sources.
A18. L7: "a new source" is a delivery of a source that arrived after the forecast was called; the chain counter resets on arrive, tick and planned boot.

## Not covered

- Supersession and two forecasts, exhaustively. `sim4` exercised them randomly only.
- Clock 0..4 with 3-4 sources, exhaustively (state space too large; needs a smarter abstraction, e.g. treat times as an order, or a symbolic checker).
- Concurrency inside a boot beyond interleaving of the bootstrap steps with other actions (they interleave freely with arrive, attach, call).
- L1, L5, L9 (see above).
- No liveness (fairness) check anywhere; all properties are safety.
