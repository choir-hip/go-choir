# Event sameness in the Autopaper object graph: hold the race, link the rest (design, 2026-12-09)

Standing: undecided | kind: wanted | settled-by: a two-seat design review and the owner's answers in section 12, then the concurrent drill of section 10

**Status: a proposal, not built.** Station G1 of [the learning and trust mission](../definitions/choir-learning-trust-2026-12-08.md), the part the step 1+2 design (`docs/design/graph-event-identity-2026-12-09.md`, lane `g1-step1a` at `9b47c184a`, not yet on main; called "the step design" here) deferred in its section 9. No code. It replaces the merge design that failed review (round 2: seat 1's s1-1 and s1-2, seat 2's B1, B4, B6, B8). Every file:line was read in lane `g1-merge-design` at origin/main `8e5615e7f`; a guess is marked INFERENCE or UNVERIFIED.

**Changes this design asks of the step design.** None to its mechanisms; it builds on steps 1b, 1c and 2 as accepted. Four notes the step builders should honour so this design lands additively:
1. The export's rule "no outcome for an item means pending, never written" (step design 4.1) holds for **every item kind**, including kinds a later step adds; this design's old-host answer rests on it.
2. Step 1c's count is written as a function of a **set** of graph event ids (one id in 1c), so this design passes a component without rewriting it.
3. Step 1b's purge pages claims by owner and kind with a new paged query (step design section 8); build it generic in the kind, since this design pages two more kinds with it.
4. The neighbours answer (step design 4.2) keeps its per-neighbour entries open to additive fields; this design adds `foreign_pending` and a per-event `component`.

## 1. The frame

**What is the thing?** Not "two events to merge". A split is two **observations of one occurrence** made by two computers that could not see each other. Each event is a true record of what its computer saw; neither is wrong, and neither should be rewritten or ranked above the other. What is missing is a **relation**: these two events are the same occurrence. So the graph-level identity is an **equivalence over events** (a same-occurrence relation, each link with its evidence), and readers resolve it to a component. There is **no canonical event**: no ordering, so no clock to trust (s1-2); no root, so no chain to walk to (B1); no headline authority; nothing rewritten or re-keyed (must_preserve); every old id stays valid and is its own alias (B8: no alias kind is needed).

**Can the split be prevented instead of repaired?** Partly, and that is the bigger lever. The physical bound (section 2) is set by the flush's 60-second batching, not by the model: two computers race only while neither has exported. But the corpus service already knows, at the moment of the race, that another computer holds a near capture **with no event yet**. One bit in the neighbours answer lets the later side wait one flush instead of minting, with a tiebreak no clock can bend. Prevention shrinks the residual to captures not yet embedded and exports that fail; repair can then be rare and strict.

**Can the corpus service derive sameness mechanically?** Tempting, and rejected as evidence. Every event question is a Jev `choice` (`event_layer.go:1006-1090`; SYSTEM1.md:72), whose probabilities over the options sum to one. A later capture that puts 0.45 on each of two events is not saying "both"; it is uncertain, and the 0.85 to 0.92 band of exactly that uncertainty was where topic merges faked corroboration (`event_layer.go:74-77`, docs/problems/event-layer-false-merges-at-marginal-p-2026-10-16.md: 3 of 43 false at 0.85 to 0.92, and one judge disputed a join at 0.98). Split mass is kept as a **free counter of residual splits** (section 10), never as a link.

**Who is harmed by which error, and which should the default favour?** A false link adds another event's publishers to an occurrence: fake corroboration, the exact defect of 2026-10-16, which G3 would turn into a wrong trust score and which nobody sees until a person samples it. A miss leaves corroboration undercounted for one occurrence, is visible as a counter, and costs a source a little credit it would have earned. **The default favours misses**: a link counts only when **both** minting computers assert it at the join bar, and any link can be retracted by the owner with no rewrite.

**One mechanism for several jobs.** The relation is "two ids of one custodian kind name one thing, asserted from both sides, retractable, resolved by readers as a component". Story sameness across newsrooms and the entity merge of GD7 have the same shape: an assertion row per side, an edge for the walk, a retraction row, one component reader. Nothing here is built for them; the kinds and the reader are named so that a later station can reuse the pattern rather than invent a second one.

**Frames rejected.** (i) Merge with a canonical end (`merged_into`, earliest first-seen wins): needs an ordering someone controls (s1-2), grows chains (B1), lets one side absorb the other (B4). (ii) Sameness derived by the corpus service from vectors or split mass: a judge inside the corpus service (excluded) and the failure mode of 2026-10-16. (iii) Reservation by neighbourhood in the corpus service (a mint lock on a vector region): the host would decide what is near enough, which is judging.

## 2. The physical bound, and the hold

**Facts.** A flush starts 60 s after the first capture queued (`eventFlushInterval`, `event_layer.go:39`, timer at `:1138`), so a capture waits w in [0, 60] s. Its one neighbours request precedes its one Jev call (`:340-342`, `:858-909`). Export runs at the flush's tail (step design section 6). A written capture wakes the embedder at once when it is idle (`vector_worker.go:1382`, `wakeChan`); during a pass the id waits for the pass (UNVERIFIED how long on the paper). Sources poll every 15 min by default (`source_schedule.go:40`).

**The race.** Capture a reaches computer A at time a, capture b reaches B at b >= a. B joins A's event only if, when B asks for neighbours at b + w_b, A's export is done (a + w_a + d_a, d_a the flush's duration) and both captures are embedded. So, with both embedded, **B splits from A iff b - a < w_a + d_a - w_b, a window of at most 60 s + d_a**; inside it A also mints (it never saw B). INFERENCE: with a 15-minute poll and two outlets publishing together, capture times differ by up to 15 min, and about a quarter of first pairs fall inside a 2-minute window (2 x 2/15 - (2/15)^2 = 0.25). No live reading exists; section 10 measures the curve.

**The hold (prevention, rides no extra call).** Corpusd marks a neighbour `foreign_pending: true` when it is another computer's capture of the same owner with no complete membership (step design 3: claim and edge). The flush, before building its questions, holds a pending capture when **one of its first `eventNeighbourLimit` (12, `:58`) neighbours is `foreign_pending` and that neighbour's capture id is lexically smaller than its own** (a capture id is a hash with no computer and no clock in it, `sourcegraph/captures.go:171-172` per the step design; both sides compute the same order, so exactly one side waits and no pair can wait on each other). A held capture is asked no question in this flush, is set aside, and re-enters the queue when the drain ends, which starts the ordinary 60-s timer (never inside the drain loop of `:1172-1189`, which would spin). It is held **at most 2 flushes**, then asked normally. The smaller side mints and exports; the held side's next flush sees the graph event inline and joins it (step 2's path).

**What the hold costs.** No question is asked twice: a held capture's one question moves to a later call. Calls per flush do not change. On a quiet computer a held capture alone can make a flush that would not otherwise have run; that is the same one question, one flush later, not a second call for it. INFERENCE: a spurious hold (an unrelated foreign capture among the 12) delays a capture by one flush and costs nothing else.

**The residual after the hold.** A split survives only when (1) the smaller capture is not yet embedded or not yet written when the larger side asks (vector backlog), (2) the smaller side's flush or export fails for 2 of the larger side's flushes, (3) the near capture is not among the 12, or (4) one side runs an old guest. Those are repaired by section 3 to 7.

## 3. The relation: rows, ids, custodian (corpusd, Store B)

| Thing | Kind | Id | Carries |
|---|---|---|---|
| Assertion | object `choir.event_sameness`, key `same:<event_id>:<other_event_id>` | `BuildCanonicalID(kind, owner, StableSuffixFromKey(key))` (`objectgraph/object.go:124,214`) | `event_id` (the asserter's own mint), `other_event_id`, `verdict` (`same` or `different`), `p`, `opener_capture_id`, `decision_id`, `model`, `computer_id`, `basis: guest_asserted`, `recorded_at` (corpusd clock) |
| Walk edge | edge `same_occurrence`, from the asserter's graph event object to the other's | `BuildEdgeID(from, to, kind, nil)` (`object.go:218`): no metadata, so a retry is the same edge | nothing; the assertion holds the fields. Written only for `verdict: same` |
| Retraction | object `choir.event_sameness_retraction`, key `retract:<event_id>:<other_event_id>` | as above | `actor`, `reason` (<= 300 runes), `recorded_at` |

**Primitives (read in code).** `InsertObjectIfAbsent` is `ON CONFLICT DO NOTHING` and reports whether it inserted (`platform/objectgraph_store.go:189-226`); `PutEdge` is an unconditional upsert that resets `tombstone` (`:396-418`); `PutBatch` upserts objects in a transaction and is not conditional (`:876-901`). So each assertion and each retraction is **once-written** by `InsertObjectIfAbsent`; the first answer of a side about a pair is its answer for ever; nothing is updated or tombstoned. Write order per item as the step design's claims: check, insert the assertion, then upsert the edge from the assertion's own fields; answer `written` or `existing` only after the edge. **Host completion:** an export that names an assertion whose `same` edge is missing writes it before answering. A retraction is never expressed as a tombstone, because a later upsert of the edge would resurrect it (`:396-418`); readers check the retraction row instead.

All three kinds are corpusd-owned, `Store: StoreTypeDolt`, `IdentityMode: IdentityExternalKey`, writer corpusd, **not Reserved**, registered in the same commit as the route that writes them (a Reserved kind must have the Autoradio writer and a corpusd-owned kind the corpusd writer: `objectgraph/writer_gate_test.go:25-44`), with custodian claims in `internal/kernelservice/kernelservice.go`. Exempt from time-based retention; deleted only by the owner's purge (section 8).

## 4. Authority: who may write, and what counts

**An assertion item** rides the export route (`POST /internal/platform/graph-events`, step design 4.1), same auth (the guest bound to the body's owner and computer, or an internal caller; the mechanical checks apply to every caller). Per item, before any write:
- `event_id` must equal the shared `eventID(computer_id, opener_capture_id)` and the opener must be the caller's own eligible capture (the step design's minted-event check), else `refused:not_minter`. **A computer speaks only for events it minted.**
- `other_event_id`'s graph object must exist under the body's owner (`unknown_event` otherwise; another owner's id is `unknown_event`, no oracle), and its minting `computer_id` must differ from the caller's, else `refused:same_minter`.
- `verdict` is `same` or `different`; `p` in [0.92, 1] (`eventJoinP`, `event_layer.go:77`), else `refused:bad_p`; `decision_id` 1 to 128 runes.
- Outcomes as 4.1: `written`, `existing` (with the stored verdict), `refused:<reason>`, `unknown_event`, `pending`; **an item with no outcome is pending, never written** (B6).

**What counts.** A link between X and Y **counts** only when both directions exist with `verdict: same` (X's minter asserted Y and Y's minter asserted X) and neither direction, nor the pair, has a retraction. One assertion is a candidate that counts for nothing. So **one computer cannot absorb another's event or inflate its count** (B4): it can write only from its own events, and its assertion moves nothing until the other minter's own flush, on its own capture, agrees. What is left: two computers of one owner both misled the same way (correlated, since both read the same two titles: INFERENCE, the two judgements are not independent), and the step design's residual that a computer can join its own captures to any event of its owner. Nothing counts toward a score before G3's re-fetch audit (step design Q1).

**A retraction** rides a new route, `POST /internal/platform/graph-events/retract`, **internal callers only** (`trustedInternalCaller`; a bound guest is 403): `{owner_id, event_id, other_event_id, actor, reason}`. It writes both directions' retraction rows (`InsertObjectIfAbsent`), whether or not assertions exist yet, so a retraction can also block a pair before anyone asserts it.

## 5. Readers: the component, its count, its bound

**One reader**, `ResolveSameness(ctx, owner, eventIDs) -> map[event_id]Component`, used by the read route, the neighbours answer and the count. Breadth-first over counted links, with a visited set, **no hop limit**:
1. frontier = the asked events; `ListEdgesFromAny(frontier, same_occurrence, limit)` (`objectgraph_store.go:466-498`) with an explicit limit of 64 per frontier event, a result reaching the limit being an error, never a cut (limit 0 means 50: step design F79);
2. the targets not yet visited are candidates; one more `ListEdgesFromAny` over the candidates reads their edges; a candidate is admitted only if it has the edge back;
3. the retraction ids of every admitted link are computed from the keys and read with `GetObjects` in chunks of 1,000; a retracted link is dropped (its far end is admitted only through another link);
4. the admitted candidates are the next frontier, and their edges are already read.

**Bound.** At most 2 statements per layer plus the retraction chunks; layers <= component size. A component past **1,000 events** answers `state: too_large` and its count the string `"unavailable: component too large"`, never a number and never a smaller component; it is counted in stats. INFERENCE: a mutual link needs two minters to agree, so a component is about one event per racing computer; 1,000 is a fault signal, not growth. **A chain of nine resolves as one component** (B1): nine layers, at most 18 edge statements.

**The component** answers `{name, events:[event_id...], links, state}`. `name` is the lexically smallest `event_id` in it: a pure function of the rows, used to say "these computers were offered the same thing" and nothing else; it carries no headline and grants nothing. It can change when the component grows; no event id changes.

**The count** (step 1c over a set): distinct publisher keys among the complete members (p >= 0.92) of **every event in the component**, each key once, the paper's key excluded as a set, keys through G2a's `ReadAttribution`, an error is `unavailable`. The read route's per-event `corroboration` becomes the component's; stats add `links_counted`, `half_links` (one direction only), `disagreements` (one `same`, one `different`), `retracted`, `too_large`.

**The guest's reading.** The neighbours answer's `graph_events` entries gain `component {name, events}` (additive). `eventShortlistFor` (`event_layer.go:480-512`) maps every event of one component to **one candidate**: this computer's own or mirrored view of a member if it has one (the step design's `mapped_local` rule), else the member the nearest neighbour pointed at. The candidate shows that member's own headline, and a join writes that member: each membership is a judgement against the event it lands in, so a later retraction leaves every membership true. Offering one candidate per component is what stops a later capture's mass from splitting across two linked events.

## 6. Undo

Append-only. The owner (through the lead's script on the owner's word) retracts a pair; readers drop the link at once, the component splits, the count falls; nothing is deleted and no event or membership changes. A retracted pair stays retracted: a later assertion of it is written (or `existing`) and still does not count. There is no un-retract row (residual R6). Memberships joined while the link stood stay in the event they joined (section 5). A wrong **join** (one capture in a wrong event) is still not undoable (step design R3); the retraction row is the shape that a later membership retraction would take (section 1).

## 7. The question: the second look, and when each pair is asked

**What is asked.** For a recent own mint, the flush asks about its **opener** (the capture that opened it, read from the local membership row with `Opened: true`: `store/world_event.go:48-69`, title, outlet and URL; it has no summary) against each **foreign graph event** found near it. One question per (opener, foreign event) pair, so two true candidates never split one question's mass:
```
"s3": {"type":"choice", "instructions": eventDefinition + " Does state.events.g2 report the same incident as state.openers.o1? ...",
       "criteria": {"same": "...", "different": "..."}, "choices": ["same","different"]}
```
The state gains `openers` (title, outlet) and the foreign events (headline only, as step 2's graph candidates). A top answer at p >= 0.92 is exported as an assertion with its verdict; below that nothing is exported and the pair is not asked again in this process. INFERENCE: this two-option form is calibrated nowhere (SYSTEM1.md:226-230: calibration differs by question form); 0.92 is inherited, both sides must clear it, and the drill measures the result (section 10).

**How pairs are found, with no new request and no pending capture near them (s1-1).** Each own mint has a **schedule**: ages 2, 4, 8, ... 4096 minutes after its `first_seen` on the local clock (12 points, the last near 68 h, inside `eventRecentHorizon` 72 h, `event_layer.go:69`). A flush adds to its **one neighbours request** the opener ids of own mints that passed a point since they were last included (they are the caller's own captures, which the route already accepts; the request count stays `ceil(ids / 5,000)`, `eventNeighbourBatch`, `:62`). For each opener the answer's neighbours give graph events; a candidate is an event minted by another computer, not already in the opener event's component, and not asked in this process. **The pair rides whatever flush comes next on that computer, triggered by any capture of any source.** Both minters run the schedule, so both sides of every split are asked.

**When, exactly, and the worst case.** Let t be the age of A's mint when B's event became visible near A's opener (exported and embedded). A asks at its first flush after the first point >= t: **delay <= max(2 min, 2t) plus the time to A's next flush**; B the same on its side. A typical race (mints within 2 minutes, exports at the flush's tail) is visible by age 4 min, so on busy computers both sides have asserted within about 5 to 6 minutes of the later mint (INFERENCE, measured in section 10). A computer that does not flush before 68 h after its mint never asks: its side stays missing and the pair is a `half_link`.

**Headroom, never an extra call.** The flush plans its calls as today and as step 2 does (`planJevCalls`, `:358-380`, the call at `:367`). The second-look questions and their state are then offered to each chunk in turn at its run-time preparation (`eventPrepareChunk`, `:530-548`): kept on the first chunk whose preparation with them neither splits nor needs a fallback (summary dropped, candidate dropped: `:537-545`) that the preparation without them did not, and `jevbudget.Fits` holds. If no chunk has room they are skipped, counted `sameness_skipped_budget` with `jevbudget.Limit(state, questions)` naming the vendor's limit (SYSTEM1.md section 3.3; not a quota of ours), and stay due for the next flush. Answers are keyed `s1..sN` and parsed beside the `k` answers (`:652`); a missing or refused answer leaves the pair due.

**Free measure.** A pending capture's answer that puts >= 0.25 on each of two offered candidates from different components is counted `split_mass` in the flush line (`eventFlushLine`, `:1237`): a residual split seen by the model's own uncertainty, written nowhere.

## 8. Skew, restarts, purge

**New guest, old host.** A step-2 host decodes the export without the assertion items and returns no outcome for them: **pending**, resent with the next export at most 3 flushes, then given up for the process (`sameness_gave_up`); the answer stays in memory for those resends, the question is not asked again. A host without `component` in the neighbours answer: the guest offers events as step 2 does (no collapse), counted `component_unavailable`. A host without `foreign_pending`: no hold. A 404 keeps every item pending (step design F57).
**Old guest, new host.** A step-2 guest sends no assertions and decodes `component` and `foreign_pending` as unknown fields; its events can only collect `half_links` until it upgrades and its schedule reaches them (within 68 h of the mint, or never).
**Restarts.** Nothing runs at boot. The schedule, the asked set, held captures and unexported answers live in memory. After a restart an opener is included at its **next point after the boot**; points passed before the boot are not caught up (no resumer, no marker); an answer lost in a crash is asked again at that point, once. Held captures die with the queue, as queued captures do today (step design R8).
**Purge of owner X**, before the step design's steps (events last): list X's `choir.event_sameness` rows in pages (explicit limit, cursor), `DeleteEdgesFrom` their `event_id` objects for `same_occurrence`, delete the assertions, then page and delete X's retractions. Re-runnable: assertions stay listable until deleted. Nothing of owner Y is touched; no edge crosses owners (section 4).

## 9. Landing

Depends on step design 1b, 1c and 2 deployed. **Class: red** for both steps (registry kinds, a guest-reachable write path, the neighbours answer, a candidate in an existing model call). Each step: `Ring-Expedite`, a change entry, corrections to `docs/current-architecture.md` and `docs/system-map.md`, `scripts/check-guest-security-epoch --base origin/main`, `Security-Effect` written by the author and never a review trailer the author wrote.

| Step | Adds | Guest-security | Rollback |
|---|---|---|---|
| S1 host | the three kinds and custodian claims **with their writer**; assertion items in the export handler; the internal retract route (one line in `RegisterObjectGraphRoutes`, `objectgraph_handlers.go:19-27`); `ResolveSameness`; component in the read route, the count, stats and the neighbours answer; `foreign_pending`; purge | triggered (`objectgraph_handlers.go`) | revert: rows stay, unread; counts fall back to per-event; no guest sends assertions yet |
| S2 guest | the hold; the schedule; opener ids in the neighbours request; the second-look questions under the headroom rule; assertion export; one candidate per component; counters | triggered (`internal/agentcore/`); no siterelay change (the retract route is not guest-reachable) | revert: nothing is asked or held; assertions written stay and keep counting where both sides exist |

## 10. Failure list (tests first; each names the change that makes it fail)

P = package on the Postgres-backed store (a skip is a failure), U = unit, D = deployed drill.

| # | Test | Mutation | Lv | St |
|---|---|---|---|---|
| S1 | One side asserts `same`: component of one, count per event, `half_links` 1 | a link counted on one assertion | P | S1 |
| S2 | **False merge and its undo:** a near-miss pair linked by both sides; count is the union; retract; count is per event again, no row deleted or changed; both sides re-export: `existing`, still uncounted | the retraction ignored; a re-assertion resurrects; a delete | P | S1 |
| S3 | **Opposite answers:** A `same` 0.95, B `different` 0.95: no link, `disagreements` 1, no edge from B | a link on A's word; an edge for `different` | P | S1 |
| S4 | **Three-way:** A~B and B~C mutual, A~C never asked: one component of 3, each key once over all three | direct links only | P | S1 |
| S5 | **Chain of nine:** one component, name the smallest id, every key once, at most 18 edge statements | any hop limit under 9 | P | S1 |
| S6 | 1,000 events resolve; 1,001 answer `too_large` and the unavailable string, never a number; an edge list at its limit errors | a truncated component; limit 0 | P | S1 |
| S7 | **Authority:** B asserts from A's event (`not_minter`), to its own other event (`same_minter`), to another owner's id (`unknown_event`, no row), p 0.91 (`bad_p`); an internal caller meets the same checks; a bound guest on the retract route is 403 | ownership taken from the body; a guest may retract | P | S1 |
| S8 | **Old host:** the guest against a step-2 host fixture gets no outcome for assertion items: pending, resent at most 3 flushes, `sameness_gave_up`, never counted written | a missing outcome read as success | P | S2 |
| S9 | **Old guest:** a step-2 request and decoder against the new host: nothing written, unknown fields ignored, its answers otherwise byte-identical | a field the old decoder rejects | P, U | S1 |
| S10 | **Paper's own outlet:** a component whose second event's only key is the paper's counts 1, as one event would | the paper's key counted through another event | P | S1 |
| S11 | **Owner purge:** X's assertions, retractions and `same_occurrence` edges gone, more than 50 of each paged, crash after each step and rerun; Y unchanged | default limit; edges left | P | S1 |
| S12 | A crash between assertion and edge: the next export of the item completes the edge, then `existing` | answering before the edge | P | S1 |
| S13 | Retention: rows with an old `created_at` survive every retention and sweep entry | a sweep names the kinds | P | S1 |
| S14 | **s1-1:** a split pair is asked in a flush whose only pending capture is unrelated and far from both events | openers asked only near a pending capture | P | S2 |
| S15 | Schedule: an opener is included at the first flush after 2, 4, 8 ... min and not in flushes between; a quiet gap collapses passed points into one inclusion | an opener in every flush; points lost in-process | U | S2 |
| S16 | Headroom: a chunk at 31.9k tokens of 32k skips the questions, `sameness_skipped_budget` names the limit, calls equal the baseline, the pair is asked next flush | a second call; a forced split or fallback | P | S2 |
| S17 | **Restart:** zero requests and questions at boot; the first flush includes only openers whose next point passed after boot | a boot resumer; catch-up of pre-boot points | P | S2 |
| S18 | **Hold:** a and b race, a < b: b is held, asks no question, is re-queued after the drain (no second neighbours request inside it), joins a's event next flush; a is never held; after 2 holds b is asked | both hold; an unbounded hold; a spin in the drain | P | S2 |
| S19 | One candidate per component: a capture near two linked events is offered one, its local member if any; the join writes that member | both offered | P | S2 |
| S20 | `split_mass` counts a 0.45/0.45 answer across two unlinked components and writes nothing | a row or edge from split mass | U | S2 |
| S21 | Event ids, event rows and memberships are byte-identical before and after links and retractions | any write to an event or claim | P | S1 |
| S22 | Drill, section 11 | | D | S2 |

## 11. The measure (two drill computers, drill account only, never the paper)

`scripts/proofs/graph-event-sameness-deployed.sh`, run by the lead after S2 deploys; no host name or token in it. Two drill computers D1 and D2 under one owner on the build under test; the previous build's run of the same script gives the call baseline. Filler captures from a third feed reach both every minute so that flushes run (the second look rides them, S14). Fixtures are public items chosen and labelled by someone other than the builder: 30 **same-occurrence** pairs (two outlets, one incident) and 20 **near-miss** pairs (same story, place or actors, different incident, per `eventDefinition`, `event_layer.go:959`), each recorded with its reason.

1. **Window curve (measured, no bar):** 5 same-occurrence pairs at each offset 0, 30, 60, 120, 300 s between D1's and D2's capture; record minted-twice per offset, with and without the hold (the previous build has none).
2. **Concurrent repair:** 20 same-occurrence pairs captured within the same 10 s. Read the graph 15 min later.
3. **False links:** the 20 near-miss pairs captured the same way. Read 15 min later.

**Bars, written now, before any drill:** (a) at least 17 of 20 concurrent pairs end as one event or one counted component, with corroboration >= 2; (b) **zero** counted links among the 20 near-miss pairs (one false link fails the drill); (c) `calls=` per flush equals the baseline on every flush; (d) both computers' next flush after the read offers one candidate per occurring pair with the same component name. Reported beside the bars: holds, `half_links`, `disagreements`, `sameness_skipped_budget`, `split_mass`. Calibration claim: [20261209T0714Z-g1-sameness-drill-meets-its-bars](../calibration/claims/20261209T0714Z-g1-sameness-drill-meets-its-bars.md).

## 12. Residuals and owner questions

**Residuals.** R1 a race inside the embedder's lag, or with a failed export, still splits, and is repaired only if both computers flush within 68 h. R2 a pair one side never asks (old guest, quiet computer, retrieval miss beyond the 12 neighbours) stays a half link: a counted miss. R3 the two judgements read nearly the same two titles and are correlated; the mutual rule is mainly an authority guard. R4 the two-option question's calibration is unmeasured; 0.92 is inherited. R5 a component's name changes as it grows. R6 no un-retract; a retraction is final for its pair. R7 a retraction needs a person to notice; nothing detects a false link except the drill, a sample and later G3. R8 same-computer splits (a changed doc hash, step design F45) are not linked (`same_minter`). R9 wire copies still overcount (step design R5). R10 no score moves on any of this before G3's audit.

- **Q1 The excluded list.** The mission excludes "story merging and a judge inside the corpus service". This design merges no story: stories and their publication ids are untouched. And the corpus service judges nothing: it checks who minted what, a hash, a range and whether two rows exist; the only judgement is the computers' own Jev answer, asked inside the flush's existing call, as the station's scope already puts event sameness ("sameness stays a Jev judgement in the computer's existing event flush"). **Default: proceed; the owner may object.**
- **Q2 Both minters must agree** before a link counts, favouring misses. Default: yes.
- **Q3 Acceptance reading:** "one identity however many computers saw it" is one counted component; "offered the same event id" is one candidate with one component name; event ids are never rewritten. Default: accept.
- **Q4 Retraction** by internal callers only, on the owner's word, final for its pair. Default: yes.
- **Q5 The hold** (a capture waits at most 2 flushes when a smaller foreign capture near it has no event). Default: yes.
- **Q6 The bars of section 11.** Default: accept as written; N7 (the second paper computer) waits for them.

## 13. Findings answered

| Finding | Answer |
|---|---|
| s1-1 pairs asked only near a pending capture | section 7, the opener schedule on any flush; S14, S15 |
| s1-2 canonical order on a guest clock | section 1: no canonical end; the hold's order is the capture id; S18 |
| s2-B1 hop limit, "chains stay short" | section 5: no hop limit, a visited set, a size refusal that is never a number; S5, S6 |
| s2-B4 one computer absorbs another's event | section 4: assert only from own mints, both sides must agree; S1, S3, S7 |
| s2-B6 merge to an old host read as success | section 8: no outcome is pending; S8 |
| s2-B8 alias kind undefined | section 1: none exists; every old id is its own alias and resolves to its component |
| no undo of a wrong join; false merge worse than a miss | section 6 (links undoable; joins still not, R3 of the step design); section 1 default |
| step design section 9 items 1 to 6 | 5; 4, 7; 4; 8; 1; 6, 7, 10, 11 |
