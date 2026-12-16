# Event sameness in the Autopaper object graph: hold the race, link the rest (design, 2026-12-09, round 3)

Standing: undecided | kind: wanted | settled-by: a second two-seat design review, the calibration drill of section 11 and the builds; the owner answered question 1 on 2026-12-09 ("i agree with event-merge wording and attribution writer")

**Status: a proposal, not built.** Station G1 of `the learning and trust mission` (`choir-learning-trust-2026-12-08.md`, in git history prior to 2026-12-16), the part the step 1+2 design (`docs/design/graph-event-identity-2026-12-09.md`, lane `g1-step1a`, not on main; "the step design") deferred in its section 9. No code. This is the revision after round 2 (both seats REVISE, frame sound). Every file:line was read in lane `g1-merge-design` rebased on origin/main `a3f8f5d09`; a guess is marked INFERENCE or UNVERIFIED. **The owner answered question 1 on 2026-12-09 (section 12); the steps may land in turn after their reviews.**

**Changes this design asks of the step design.** These are changes, not "none"; the step lane is not on main, so if it is frozen they land in step S1 of section 9. Each is named by its field or function where the step design has one.
1. The export's rule "no outcome for an item means pending, never written" (step design 4.1) holds for every item kind, including kinds a later step adds.
2. Step 1c's count (the function of 5, unnamed in the step design; the builder names it) takes a **set of graph event ids** instead of one `event_id`.
3. Step 1b's paged claim list by owner and kind in `objectgraph_store.go` (step design 8, limit never 0) is **generic in the kind**, so this design's purge reuses it.
4. The neighbours answer's per-event `graph_events` entries stay open to additive fields: `foreign_pending`, `group_id`, `opener_summary`.
5. **`opened_by`** (the opener capture id, an `events[]` field of the export, step design 4.1) is **stored on the graph event object, written once at creation by step 1b** and validated as the caller's own capture. Assertion validation, the group id and `ResolveSameness` read the stored field only.

## 1. The frame

**What is the thing?** Two computers of one owner can mint two graph events for one occurrence when their captures race. The relation "these two events are the same occurrence" is an assertion by each minter about its own event, retractable, resolved by readers into a **group**. No event, id or membership is rewritten.

**The group id (ruling R-A).** Every reader returns, for an event, the **group id**: the event id of the member whose **opener capture id is smallest**. The opener capture id is the event object's stored `opened_by` (item 5 above), read from that field only, never from a request and never from the capture object (it may be purged). A capture id is a hash with no clock and no computer (`sourcegraph/captures.go:171-172` per the step design). A guest can still choose which capture opens its own event, so the order is not unbendable; bending it moves a label only, since nothing is privileged in content: headline, members and publishers are read per member. Both computers are offered the same id for the group, which is what the mission acceptance asks ("offered the same event id").

Plainly: the group id **can change when the group grows** (a member with a smaller opener joins) and **a retraction can split a group**, giving each part its own id. Nothing stores a group id; readers resolve it at every read from the rows. A group id given to a guest is valid for that flush only.

**The hash-canonical alternative (seat 2 B1), in five lines.** (1) A hash of owner and opener, with no computer, fixed at mint, would give two events two ids anyway: each computer opens a different capture of the occurrence (a capture is opened by one computer, step design 0.3, `:30`), so it deduplicates nothing. (2) A hash of the occurrence is unknown at mint: knowing it is the sameness judgement itself. (3) A canonical pointer row (smallest opener among the linked events) is the group id stored: it goes stale when the group grows or a link is retracted and needs a writer and a repair. (4) The same function derived at read cannot disagree with the rows, so the group id is that pointer without the row. (5) It is enough for the acceptance's id clause; it is not "one graph event with two origins": the group has two events, and every reader that sums per event stays per-event until G3 (the table in section 5). That is why question 1 asks the owner.

**Can the split be prevented instead of repaired?** Partly (section 2): one bit in the neighbours answer lets the later side wait one flush instead of minting, with a tiebreak no clock can bend. Repair is then for what the hold cannot see.

**Can the corpus service derive sameness mechanically?** Rejected as evidence. Every event question is a Jev `choice` whose probabilities sum to one (`event_layer.go:1006-1090`; SYSTEM1.md:72). A capture that puts 0.45 on each of two events is uncertain, not saying "both"; the 0.85 to 0.92 band of that uncertainty is where topic merges faked corroboration (`event_layer.go:74-78`; docs/problems/event-layer-false-merges-at-marginal-p-2026-10-16.md: 3 of 43 false at 0.85 to 0.92). Split mass stays a free counter, never a link.

**Who is harmed by which error?** A false link adds another event's publishers to an occurrence: fake corroboration. A miss undercounts one occurrence and is a visible counter. The default favours misses, by three means: a link counts only when both minters assert it; `different` is never exported (section 7); the first option of the question is `different` (section 7). **"Both assert" is an authority guard, not independent evidence.** The two computers read nearly the same two headlines with the same model and prompt, so their judgements are correlated; the guard stops one computer, misled or buggy or fed a crafted capture title, from linking alone, and it does not square the false-link rate. Every bound in this design is therefore stated for a single judgement (R-G iii).

**One mechanism, several jobs.** The pattern (an assertion row per side, an edge for the walk, a retraction row, one group reader) is the shape story sameness and the entity merge of GD7 would reuse. Nothing is built for them.

**Frames rejected.** (i) Merge with a canonical end by `merged_into` or first-seen (a clock someone controls, chains, absorption). (ii) Sameness derived in the corpus service from vectors (a judge inside it, excluded). (iii) A mint lock by neighbourhood in the corpus service (the host would decide what is near enough).

## 2. The physical bound, and the hold

**Facts.** A flush starts 60 s after the first capture queued (`eventFlushInterval`, `event_layer.go:39`; timer `:1137-1145`), so a capture waits w in [0, 60] s. Its neighbours request precedes its Jev call (`:858`, `eventNeighbours`). Export runs at the flush's tail (step design 6). Sources poll every 15 min by default (`source_schedule.go:40`).

**The race.** Capture a reaches computer A at a, capture b reaches B at b >= a. With both embedded, B splits from A iff b - a < w_a + d_a - w_b, a window of at most 60 s + d_a (d_a the flush duration); inside it A also mints. INFERENCE: with a 15-min poll about a quarter of first pairs fall inside a 2-minute window. No live reading exists; section 11 measures the curve.

**The hold (prevention, rides no extra Jev call).** Corpusd marks a neighbour `foreign_pending: true` when it is another computer's capture of the same owner with no complete membership (step design 3) **and younger than 10 minutes** (the capture object's `created_at`, read at corpusd; **a caller can set it**: the object create route takes the caller's `Now` as the stamp, `objectgraph_handlers.go:220-226`; UNVERIFIED that capture writes use that route, and no host-written time was found). Harmless here: a back-dated capture only loses its own protection (a split the second look repairs), a forward-dated one holds a neighbour at most 2 flushes; the group id is a label and content and count are per member. Older ones are not pending: tentative, ineligible, unresolved-after-crash captures and every capture of an old-guest computer would otherwise hold their neighbours for ever (seat 1 finding 5). Ten minutes is about three times the hold's longest wait (section below); INFERENCE, the drill reads it.

The flush holds a pending capture when one of its first `eventNeighbourLimit` (12, `:58`) neighbours is `foreign_pending` and that neighbour's capture id is lexically smaller than its own. Both sides compute the same order, so exactly one side waits and no pair waits on each other; with three computers the smallest mints and the others see its event and join. A held capture is asked no question in this flush, is set aside, and re-enters the queue when the drain ends (never inside the drain loop, `:1172`, which would spin). It is held **at most 2 flushes**, then asked normally.

**What the hold costs, all of it.** No Jev question is asked twice. **The hold moves a question to a later flush** (section 7 says what is claimed about calls). **Each held flush adds one neighbours request** (the re-queued capture asks again), counted `hold_requests`, and a quiet computer's held capture can make a flush that would not otherwise have run. A spurious hold delays a capture by a flush.

**The loss window is wider.** A held capture lives in the queue only. `stopEventLayer` drops queued items and nothing resolves them at the next boot (`event_layer.go:1205-1222`); it stays visibly unresolved. Before, the loss window of a restart was one flush interval (about 60 s); with two holds it is about three (about 3 min), and **a lost capture is never re-queued**. This is stated, counted (`hold_lost_at_stop`), and accepted: a lost capture is an unresolved capture today.

**The residual after the hold.** A split survives when (1) the smaller capture is not yet embedded or written when the larger side asks, (2) the smaller side's flush or export fails for 2 flushes, (3) the near capture is not among the 12, (4) one side runs an old guest. Sections 3 to 7 repair those.

## 3. The relation: rows, ids, custodian (corpusd, Store B)

| Thing | Kind | Id | Carries |
|---|---|---|---|
| Assertion | object `choir.event_sameness`, key `same:<event_id>:<other_event_id>` | `BuildCanonicalID(kind, owner, StableSuffixFromKey(key))` (`objectgraph/object.go:124,214`) | `event_id` (the asserter's mint), `other_event_id`, `p`, `decision_id`, `model`, `computer_id`, `basis: guest_asserted`, `recorded_at` (corpusd clock). **Only `same` is written** (section 7) |
| Walk edge | edge `same_occurrence`, from the asserter's graph event object to the other's | `BuildEdgeID(from, to, kind, nil)` (`object.go:218`): no metadata, a retry is the same edge | nothing |
| Retraction | object `choir.event_sameness_retraction`, key `retract:<event_id>:<other_event_id>` | as above | `actor`, `reason` (<= 300 runes), `recorded_at` |

**Registration (R-I).** Both object kinds **and the edge kind `same_occurrence`** are registered in `objectgraph.DefaultRegistry` in the same commit as the route that writes them: `CheckWrite` refuses an unregistered edge kind or object kind (`objectgraph/registry.go:431-445`), and a Reserved kind must have the Autoradio writer while a corpusd-owned kind has the corpusd writer, so no Reserved row waits for a later writer (`writer_gate_test.go:25-44`). All are `StoreTypeDolt`, `IdentityExternalKey`, not Reserved, with custodian claims in `internal/kernelservice/kernelservice.go`, exempt from time-based retention (and from every sweep: the design states it for all sweeps, not only the tested ones), deleted only by the owner's purge.

**Primitives (read in code).** `InsertObjectIfAbsent` is `ON CONFLICT DO NOTHING` and reports whether it inserted (`platform/objectgraph_store.go:189-226`); `PutEdge` is an unconditional upsert that resets `tombstone` (`:396-418`). So each assertion and retraction is once-written: a side's first answer about a pair is its answer for ever. Write order per item: check, insert the assertion, upsert the edge from the assertion's own fields; answer `written` or `existing` only after the edge. **Host completion:** an export naming an assertion whose edge is missing writes it before answering (a crash between the two is repaired by the next export). A retraction is never a tombstone, because a later upsert of the edge would resurrect it (`:396-418`); readers check the retraction rows.

## 4. Authority: who may write, and what counts

An assertion item rides the export route (`POST /internal/platform/graph-events`, step design 4.1), same auth. Per item, before any write:
- `event_id` names an event the caller minted: the host reads the event object's stored `opened_by` and `event_id` equals the shared `eventID(computer_id, opened_by)`, else `refused:not_minter`; no request field and no capture object is read for it. **A computer speaks only for events it minted.**
- `other_event_id`'s graph object exists under the body's owner (`unknown_event` otherwise; another owner's id is `unknown_event`, no oracle) and its minter differs from the caller, else `refused:same_minter`.
- `p` in [t, 1] where t is the threshold fixed by section 11 (0.92 until it is measured; `eventJoinP`, `event_layer.go:77`), else `refused:bad_p`; `decision_id` 1 to 128 runes. The verdict field is gone: only `same` is exported.
- Outcomes as 4.1: `written`, `existing`, `refused:<reason>`, `unknown_event`, `pending`; an item with no outcome is pending, never written.

**What counts.** A link between X and Y counts only when both directions exist and neither direction nor the pair has a retraction. One assertion is a candidate that counts for nothing, so one computer cannot absorb another's event. **The blast radius of one false link, stated honestly:** it unites two groups, and the count becomes the union of their publisher keys; with the one-per-minter rule below the union is at most one event per computer per side. Nothing counts toward a score before G3's re-fetch audit (step design Q1), so a false link today makes a wrong number nobody uses yet.

**Retraction** rides `POST /internal/platform/graph-events/retract`, internal callers only (`trustedInternalCaller`, `platform/authority.go:69-73`: the transport, the `X-Internal-Caller` marker and the host-internal credential; a bound guest is 403): `{owner_id, event_id, other_event_id, actor, reason}`. The credential is the host's own; the lead's retraction script (built in S1, no host name in it) runs on the host with it. Both directions' rows are written whether or not assertions exist, and **the reader checks both direction keys**, so a crash after one row still retracts. A mistaken retraction is final for its pair (no un-retract: residual R6).

## 5. Readers: the group, its count, its bound

**One reader**, `ResolveSameness(ctx, owner, eventIDs) -> map[event_id]Group`, used by the read route, the neighbours answer and the count. Breadth-first over counted links, a visited set, no hop limit:
1. frontier = the asked events; `ListEdgesFromAny(frontier, same_occurrence, len(frontier)*64)` (`objectgraph_store.go:466-498`: **one LIMIT for the whole query**, `NormalizedLimit` maps 0 to 50 and has no upper bound; the same sizing as `entity_page.go:411`, `len(canon)*mentionEdgeLimit`). A result that reaches the limit is an error, never a cut;
2. the targets not yet visited are candidates; one more `ListEdgesFromAny` reads their edges; a candidate is admitted only if it has the edge back;
3. the admitted candidates are the next frontier. **After the traversal ends**, retraction ids of **every pair of members** (not only the links walked), both directions, are computed from the keys and read with `GetObjects` in chunks of 1,000; retracted links are dropped; **then the member set is partitioned into components over the remaining links**, and the complete and one-per-minter rule (below) is applied to each component. So a retracted bridge splits the set and each side is judged on its own, and a retracted chord leaves its component incomplete (per event), never a group.

**Bound.** At most 2 edge statements per layer plus one `GetObjects` chunk of the members' event objects (their `computer_id` and `opened_by`, up to 1,000 per chunk) and the retraction chunks; layers <= group size. **Links per member:** the one LIMIT is `len(frontier)*64`, so a frontier of one member may read at most 63 links before the limit is reached; a result at the limit is `state: unavailable`, counted `links_over_limit` (never a cut group). The limit is not sized to the 1,000-member cap; a member with more than 63 same-occurrence links is far past the one-per-minter bound and is treated as unavailable. A component past **1,000 events** answers `state: too_large` and the count the string `"unavailable: component too large"`, never a number and never a smaller group; it raises the alarm counter `too_large` (logged once per computer per hour) and appears in stats. Any error in a statement is `state: unavailable`, never "no link" (seat 2 N10).

**The group (ruling R-C and F3).** The answer is `{group_id, events:[...], links, state}` with `group_id` as in section 1. **A connected component is a group only if it is complete** (every pair of its members is mutually asserted and unretracted, checked from the edges the walk already read, no further statement) **and holds at most one event per minting computer** (each event object carries its `computer_id`). Any other component is returned **per event**, each its own group id, its count per event, with a reason: **`conflicted`** for a same-minter excess (a computer can hold two events near one broad foreign event, `event_layer.go:1068-1073`, and A1~B, B~A2 would merge two occurrences and give the shortlist two "own" views, `eventShortlistFor`, `:480-512`), **`incomplete`** for a missing pair. Counted `groups_conflicted`, `groups_incomplete`. So A~B and B~C without A~C is no group and no summed count until A and C assert too (their own second looks can do that). This is the conservative choice: a miss, never a transitive false merge. **Cost, a residual (R13):** one wrong or adversarial link can withhold a correct group's count (a denial), seen in the two counters.

**The count** (step 1c over a set): distinct publisher keys among the complete members (p >= threshold) of every event in the group, each key once, the paper's key excluded as a set, keys through G2a's `ReadAttribution`, an error is `unavailable`. The read route's per-event `corroboration` becomes the group's. Stats add `links_counted`, `half_links` (one direction only), `retracted`, `too_large`, `groups_conflicted`, `groups_incomplete`, the group size histogram and the maximum size. A local `different` is never exported, so there is no `disagreements` counter.

**Every reader, guest and host, and what it returns before and after (ruling R-B).** Until G3 reads the group, the per-event readers below stay per-event: after a link each event still reports itself uncorroborated. This is intended and stated, not a bug.

| Reader | file:line | Before | After |
|---|---|---|---|
| guest read API of events | `event_api.go:53` (`onlyCorroborated && !v.corroborated()`) | per-event, local origins | unchanged, per-event |
| guest corroboration test | `event_layer.go:158` (`len(v.origins) >= EventMinOrigins`) | per-event local origins | unchanged |
| guest event summary (what management reads) | `event_layer.go:276` | one event as the index holds it | unchanged |
| research corpus events | `researchtools/corpus_events.go:113` (`Origins >= EventMinOrigins`) | per-event | unchanged |
| host read route | step design 4.3 | per-event corroboration | the group's count; `group_id` per event |
| host neighbours answer | step design 4.2 | `graph_events` per event | adds `group_id` per event, `foreign_pending` |
| guest shortlist | `event_layer.go:480-512` | one candidate per event | one candidate per group (below) |
| G3 trust and the paper's score | not built | n/a | reads the group through the read route; none counts before the audit |

**The guest's reading.** `eventShortlistFor` maps every event of one group to **one candidate**, identified by the group id. The candidate shows the headline of the event a join would land in: this computer's own member if it has one, else the group-id event (a mirror, step 2). Each membership is a judgement against that event's own headline, so a later retraction leaves every membership as true as it was (seat 2 N9: a membership is not corrected by a retraction; if the link was false the join was judged against the member only, which is the step design's R3 and no new risk). A conflicted group offers each event, as before.

## 6. Undo

Append-only. The owner retracts a pair on the lead's script; readers drop the link at once, the group splits (each part a new group id), the count falls; nothing is deleted. A retracted pair stays retracted: a later assertion is `existing`-or-written and does not count. Memberships joined while the link stood stay where they joined. A wrong join is still not undoable (step design R3).

## 7. The question: the second look, and when each pair is asked

**What is asked.** For a recent own mint, the flush asks about its opener (title, outlet, URL from the local membership with `Opened: true`, `store/world_event.go:48-69`) against each foreign graph event near it, one question per (opener, foreign event) pair so two candidates never split one question's mass. It is a `choice` with **options in the order `different`, `same`**: SYSTEM1.md:242 says the vendor states Jev "leans toward the first option", so the lean favours the safe answer, a miss. SYSTEM1.md:226-230 says calibration differs by question form and class, and 0.92 was learned from joins (`event_layer.go:74-78`): **it is unproven for a same/different question**, and section 11 measures it before it is trusted.

**The evidence is the evidence a join sees.** A join sees the capture's title, outlet and a summary clipped to `eventSummaryRunes` (400, `:82`; dropped first under budget, `:540`). The second look gives the same: the opener's title, outlet and summary (read from the local capture by id; UNVERIFIED that the store returns the summary of an old capture, the builder checks) and the foreign event's headline **and the summary of its opener capture** (a new additive field `opener_summary` in the neighbours answer's `graph_events` entry, clipped to 400 runes at corpusd, read from the capture object). Under the headroom rule the summaries are dropped first, then the question is skipped; a question is never sent with less evidence than a join's without the drop being counted `sameness_evidence_dropped`.

**What is exported.** Only a top answer `same` at p >= t. A `different` is **not exported at all** (a wrong one would block a pair for good, since the first write per side is final, and `different` rows are unbounded); it is local and the pair is only skipped until its next age point. Below t nothing is exported either.

**How pairs are found, with no new Jev call.** Each own mint has a schedule: ages 2, 4, 8, ... 4096 minutes after its `first_seen` (12 points, the last near 68 h, inside `eventRecentHorizon` 72 h, `:69`). A flush adds to its one neighbours request the opener ids of own mints that passed a point since they were last included, **with `exclude_own: true`** (new, owner scope only): the top 12 neighbours of an opener are mostly its own computer's captures, which would crowd out the foreign event (seat 1 finding 10), so the host drops the caller's computer's captures before taking the 12. Request count stays `ceil(ids / 5,000)` (`eventNeighbourBatch`, `:62`). A candidate is an event minted by another computer, not already in the opener event's group, and not asked at this age point. The pair rides whatever flush comes next, triggered by any capture. **A computer that does not flush before 68 h never asks**: the pair is a `half_link`.

**Calls (ruling R-D). A second-look question is a question of a later job by design.** The mission's acceptance says Jev calls per flush equal the baseline (read here as: the second look adds none); CLAUDE.md says a second call is right only when the vendor's limits refuse the first, and that queuing calls is the defect. **This design is narrower than CLAUDE.md allows** (CLAUDE.md permits a second call when the vendor's limits refuse the first; this design never sends one for a second look): a second-look question rides a call that is already going out, and when it does not fit it is **neither queued nor sent in a second call**; its age point is taken at the next flush that has room, and the schedule ends at 68 h. The flush plans its calls as today and as step 2 does (`planJevCalls`, `:358-380`); the questions are then offered to each chunk at run-time preparation (`eventPrepareChunk`, `:530-548`) and kept on the first chunk whose preparation with them neither splits nor needs a fallback that the preparation without them did not, and `jevbudget.Fits` holds (`jevbudget.go:117`). Otherwise they are skipped, counted `sameness_skipped_budget`, naming `jevbudget.Limit` (`:131`; the vendor's limit, SYSTEM1.md section 3.3, not a quota of ours).

The flush line (`eventFlushLine`, `:1237-1244`) already logs `calls=`, which is `report.Calls`, incremented on every ask including retries and halves (`:586`); that counter is unchanged. It gains two: **`calls_first_attempt`** (new: first asks only, not retries or halves) and **`calls_baseline`**, the plan for the flush's **actual capture set, held captures included in the flush that processes them, with no second-look questions**, computed by a second pass of `eventBuildChunk` and `eventPrepareChunk` (`:522`, `:530`) and `planJevCalls` (`jev_split.go:26`). Those are read-only over the index and vectors as read, and make no model call; the one write is the idempotent mark `vec.unmapped[nid] = true` (`:499`, it feeds `vector_unmapped`), so the pass runs on the same state and the mark is not double-counted. **The bar is `calls_first_attempt <= calls_baseline` on every flush.** A retry or halve (`jevNextStep`, `:588`; `resolveEventChunkAt` `:569-598`) re-prepares each half, so **second-look questions ride only a chunk's first attempt**; failures of those calls are counted apart and are not charged to the bar.

**What is claimed, plainly.** The hold moves a question from one flush to a later one, so per-flush call counts shift; the claim is **the second look adds no call to any flush, and the hold adds no call in total over the drill window**. Logged: `hold_moved_questions` per flush and the window total of `calls_first_attempt`.

**Starvation.** A computer whose call is always nearly full never has room, and its splits stay unrepaired. The skip counter shows it, and **N = 30**: when a computer has due second-look questions and skips them in 30 consecutive flushes (about 30 minutes of busy flushes, INFERENCE, a signal not a limit), the alarm counter `sameness_starved` is raised once per run of skips and logged. The owner question (section 12, Q4) asks whether this is acceptable; the default is **no extra call for second looks, ever**.

**Retries (ruling R-F).** A refused or failed second-look answer is not asked at every flush: the pair advances to its next age point (so at most 12 asks per pair in 68 h). A host refusal that cannot change (`not_minter`, `same_minter`, `bad_p`, `ineligible`) is **terminal for that pair in this process**. `pending` (an old host) is resent at most 3 flushes, then given up for the process (`sameness_gave_up`).

**Restarts (ruling R-E).** Nothing fires at boot and no obligation is resumed. The second look is a **convergent sync**: it derives its work from stored state (the local membership's `first_seen`) in a flush that runs anyway, exactly as step 1's export sync does (step design 6). **Why a held capture dies with the process and a second-look age point does not:** a held capture is queue state, which exists only in memory, and the work (a capture's first judgement) is not recorded anywhere, so nothing can re-derive it (`event_layer.go:1205-1222`); the age point is a pure function of a stored `first_seen` and the clock, so the next flush recomputes it with no marker, nothing remembered and nothing owed. **What a restart can cause, bounded:** after a restart each own mint is asked at most **one question per flush**, overdue points collapse into one inclusion, and at most the newest 1,000 own mints due are included per flush (the rest at following flushes); everything still obeys the headroom rule, so no extra call.

**Free measure.** A pending capture's answer that puts >= 0.25 on each of two candidates from different groups is counted `split_mass` in the flush line, written nowhere.

## 8. Skew, rollout, purge

**New guest, old host.** A step-2 host decodes the export without the assertion items and returns no outcome for them: pending, resent at most 3 flushes, then `sameness_gave_up`. What an old host does with an unknown item kind (drop or 400) is UNVERIFIED and is S8's fixture; a 400 keeps every item pending (step design F57). A host without `group_id`: the guest offers events as step 2 does (no collapse), counted `group_unavailable`. A host without `foreign_pending`: no hold. **Old guest, new host:** unknown fields ignored; its events only collect `half_links`.

**Rollout order.** S1 is deployed **and verified on staging** before S2 starts, so a new guest never meets a host without the route. **Rollback order:** S2 first, then S1; reverting S1 while S2 is live makes new guests lose assertions after 3 flushes (a miss). **Run the purge of this design's rows before the S1 revert**: the purge is in S1, so the revert removes it. Rows left behind are `choir.event_sameness` and retraction objects and `same_occurrence` edges of kinds the reverted registry no longer names; INFERENCE: nothing in the reverted code reads them; UNVERIFIED whether any sweep or listing trips on an unregistered kind, which is why the purge comes first.

**Purge of owner X**, before the step design's steps: list X's `choir.event_sameness` rows in pages (explicit limit, cursor), `DeleteEdgesFrom` their `event_id` objects for `same_occurrence`, delete the assertions, then page and delete the retractions. Re-runnable. No edge crosses owners.

## 9. Landing

Depends on step design 1b, 1c and 2 deployed. **S1 may be built in a lane before the owner answers question 1; no step lands or deploys before the answer.** **Class: red** for both steps: guest-reachable writes, graph custody, a new candidate in an existing model call. **Ceremony of the red class.** *Conjecture delta:* a mutual `same` at p >= t between events of two minters is one occurrence; the mutual link gets no credit for independence (section 1); only the calibration drill's single-judgement bound (section 11) is claimed. *Protected surfaces:* graph writes through corpusd, the auth of a guest write path (`objectgraph_handlers.go:19-27`), a Jev question inside the existing call. *Evidence class:* a deployed drill on the drill account. *Heresy delta:* the mission's `merged_into` and aliases are replaced by a derived relation. *Rollback:* section 8. Each step carries `Ring-Expedite`, a change entry, corrections to `docs/current-architecture.md` and `docs/system-map.md`, `scripts/check-guest-security-epoch --base origin/main`, and a `Security-Effect` trailer the author writes; `Security-Effect-Reviewed-By` only when a review backs it.

| Step | Class | Adds | Guest-security |
|---|---|---|---|
| S0 amendment | owner act, then a commit by the orchestrator's docs worker (not a commit of this design) | question 1's wording lands in the goal file | n/a |
| S1 host | red | three kinds registered **with** their writer, custodian claims; assertion items; the retract route and its script; `ResolveSameness`; group in read route, count, stats and neighbours answer; `foreign_pending`; `exclude_own`; `opener_summary`; purge | triggered |
| S2a calibration drill | yellow | the script of section 11 (the first drill); no behaviour; sets t | no |
| S2 guest | red | the hold; the schedule; opener ids; the second-look question under the headroom rule; `calls_baseline`; assertion export; one candidate per group; counters | triggered |

## 10. Failure list (tests first; each names the change that makes it fail)

P = Postgres-backed store (a skip is a failure), U = unit, D = deployed drill.

| # | Test | Mutation | Lv | St |
|---|---|---|---|---|
| S1 | One side asserts `same`: group of one, count per event, `half_links` 1 | a link counted on one assertion | P | S1 |
| S2 | False merge and undo: near-miss pair linked by both sides, count is the union; retract; per event again; no row changed; both re-export `existing`, still uncounted | retraction ignored; a re-assertion resurrects; a delete | P | S1 |
| S3 | `different` is never exported: the guest writes no row for it, and the pair is skipped until its next age point | a `different` item sent; the pair blocked for good | U | S2 |
| S4 | Three computers: A~B and B~C mutual without A~C: every event per event, `groups_incomplete` 1, no summed count; then A~C asserted: one group of 3, each key once | a transitive merge; direct links only; a conflict raised for three minters | P | S1 |
| S5 | A complete group of nine across nine computers (all 36 pairs mutual): one group, at most 18 edge statements for the walk | a hop limit under 9; completeness not checked | P | S1 |
| S6 | 1,000 events resolve; 1,001 answer `too_large` and the unavailable string, never a number, `too_large` counter raised; an edge list at its limit errors; a frontier of 100 does not error (limit 100*64) | a truncated group; a fixed limit | P | S1 |
| S7 | Authority: `not_minter`, `same_minter`, another owner's id `unknown_event` (no row), p below t `bad_p`; an internal caller meets the same checks; a bound guest on the retract route is 403 | ownership from the body; a guest may retract | P | S1 |
| S8 | Old host fixture: no outcome for assertion items is pending, resent <= 3 flushes, `sameness_gave_up`; its answer to an unknown kind is recorded | a missing outcome read as success | P | S2 |
| S9 | Old guest request and decoder against the new host: nothing written, unknown fields ignored | a field the old decoder rejects | P, U | S1 |
| S10 | The paper's own outlet in a second event counts 1 | the paper's key counted through another event | P | S1 |
| S11 | Owner purge: more than 50 of each paged, crash after each step and rerun; Y unchanged | default limit; edges left | P | S1 |
| S12 | A crash between assertion and edge: the next export completes the edge, then `existing` | answering before the edge | P | S1 |
| S13 | Rows with an old `created_at` survive every retention and sweep | a sweep names the kinds | P | S1 |
| S14 | A split pair is asked in a flush whose only pending capture is unrelated | openers asked only near a pending capture | P | S2 |
| S15 | Schedule: included at the first flush after 2, 4, 8 ... min, not between; a quiet gap collapses passed points into one | an opener in every flush | U | S2 |
| S16 | Headroom: a chunk at 31.9k of 32k skips the questions; `sameness_skipped_budget` names the limit; `calls_first_attempt <= calls_baseline`; the pair is asked next flush that has room | a second call; a forced split | P | S2 |
| S17 | Retry rule: a retry and a halve (`jevNextStep`) re-prepare with no second-look question; they ride a chunk's first attempt only | questions attached on a retry | U | S2 |
| S18 | Starvation: 30 consecutive skips raise `sameness_starved` once; 29 do not; a flush with room asks | no counter; per-flush alarm; a queue that sends later | U | S2 |
| S19 | Retries: a refused answer advances to the next point and is not asked at the next flush; a terminal refusal is not retried in the process | due at every flush; resent for 68 h | U | S2 |
| S20 | Restart: zero requests and questions at boot; the first flush asks each (opener, foreign event) pair at most once (counted per pair from the question tags), overdue points collapse, at most the newest 1,000 openers due | a boot resumer; a per-pair burst | P | S2 |
| S21 | Hold: a < b, b held, no question, re-queued after the drain (no spin), joins a's event; a never held; after 2 holds b asked; each held flush counts `hold_requests` | both hold; unbounded hold; a spin | P | S2 |
| S22 | `foreign_pending` only for captures younger than 10 min by the host's clock: an older one holds nothing | no recency bound | P | S1 |
| S23 | `exclude_own`: an opener's 12 neighbours are other computers' captures when 12 own captures are nearer | crowded out by own captures | P | S1 |
| S24 | Group id (also two retraction cases: a retracted bridge splits the set and each side is judged alone; a retracted chord makes its component incomplete, per event, never a group): the event of the smallest opener capture id; both computers' answers carry the same id; a smaller opener joining changes it; a retraction splits it; the read stores nothing | the smallest event id or first-seen; a stored id | P | S1 |
| S25 | Conflicted: two events of one computer linked through a third: every event returned by itself, counted per event, `groups_conflicted` 1; the shortlist offers each | the conflict ignored; the union counted | P | S1 |
| S26 | Question: options in the order `different`, `same`; the state carries the opener's summary and the foreign opener summary; under budget the summaries are dropped first and counted | `same` first; headline only | U | S2 |
| S27 | Registry: both kinds and the edge kind registered with their writer; `CheckWrite` of an unregistered edge refuses; the writer-gate test passes with no Reserved row | a kind added without its writer | U | S1 |
| S28 | Retraction half-row: a crash after one direction's row still retracts; a retraction before any assertion blocks the pair | only one direction read | P | S1 |
| S29 | Candidate per group: a capture near two linked events is offered one, the group id, whose join lands in its own member | both offered | P | S2 |
| S30 | Event ids, rows and memberships byte-identical before and after links and retractions | any write to an event or claim | P | S1 |
| S31 | An error in the second look's neighbours request or `ResolveSameness` is `unavailable`, skipped, counted; never "no group" | an error read as absence | U | S2 |
| S32 | Calibration drill and deployed drill, section 11 | | D | S2a, S2 |
| S33 | Three-way hold: three computers, captures a < b < c all near: a mints, b and c wait and join a's event; no spin; each held flush counts `hold_requests` | both wait; all mint | P | S2 |
| S34 | A new guest against a host with no `group_id`: no collapse, `group_unavailable` counted, candidates as step 2 | a missing field read as a group | U | S2 |
| S35 | Baseline with a held capture: the flush that processes the held capture plans its baseline with it in the set; the question moved from the earlier flush is counted `hold_moved_questions` | a baseline that leaves held captures out | U | S2 |
| S36 | Guest readers of section 5's table return the same output before and after a link | a guest reader summing the group | P | S1 |
| S37 | `opened_by` is stored once at creation; an assertion carrying another opener is ignored or refused; the group id is unchanged after the opener capture is purged; no reader reads a request field or the capture object for it | an opener read from the request; from the capture | P | S1 |
| S38 | `hold_moved_questions`: a capture held one flush counts its moved questions in the flush that held it, and the window total equals the sum over flushes | a counter that is never set | U | S2 |
| S39 | The baseline pass cannot change the real pass's chunk partition: the same chunks and splits with and without it | the baseline pass mutating the index or `vec` state | U | S2 |

## 11. The measure (drill account only, never the paper)

**First, a calibration drill (S2a).** The `scripts/proofs/graph-event-sameness-calibration.sh` script, run by the lead, asks the second-look question (section 7 form, order and evidence) of a labelled set through the same call builder, in a call composed as production composes it (beside event questions). **Each labelled pair is asked 3 times, and a pair counts false if any ask says `same` at the threshold.** **n = 100 near-miss pairs** (same story, place or actors, different incident, per `eventDefinition`, `event_layer.go:959`) **and 40 same-occurrence pairs**, from captures of the drill account; near-miss pairs are chosen from the vector-near pairs the drill account's index returns, not by hand where possible, and if hand-picked the bound holds for that set only, each with a recorded reason, labelled **by someone who is not the design author, the fixture builder or the S2 builder, who never sees the model's answers** (seat 2 N8). The threshold t is chosen **once** from the fixed grid {0.92, 0.95, 0.98}: the smallest value at which none of the 100 near-miss pairs is answered `same`, and written in this document; if none, **the second look is not built**, the hold stands alone, and that outcome (the 17/20 and same-id acceptance may then be unmet) goes back to the owner as the station's result.

**The bound, in words.** Zero false `same` among 100 near-miss pairs bounds the per-pair false-link rate below **3% at 95% confidence** (1 - 0.05^(1/100) = 2.95%). That bound is for a threshold fixed in advance; a value chosen from the grid after looking is optimistic, so a chosen t above 0.92 is confirmed on a **fresh 100** pairs before S2 lands. The 40 same pairs give the hit rate, reported with its interval, no bar. The bound is for one judgement on this labelled distribution (here the any-of-3 rule), **not for a pair across up to 12 age points**, whose false-link rate is higher and is reported, not bounded; "both assert" earns no credit toward it (section 1).

**Then, the deployed drill (S2).** `scripts/proofs/graph-event-sameness-deployed.sh`: two drill computers D1, D2, one owner; the previous build's run gives the baseline; a filler feed reaches both every minute so flushes run (the second look rides them, S14). **The feed's size is sized in S2a from the measured headroom and recorded in the drill report, so a flush has call headroom (`jevbudget.Fits` with room): the 17/20 bar needs that headroom, and a fail with `sameness_skipped_budget` above 0 is reported as skipped questions, not as a model miss.** Fixtures labelled as above.
1. **Window curve (no bar):** 5 same pairs at each offset 0, 30, 60, 120, 300 s, minted-twice per offset, with and without the hold.
2. **Concurrent repair:** 20 same pairs captured within the same 10 s, **each computer holding a different outlet's report**; read 15 min later.
3. **False links:** 100 fresh near-miss pairs captured the same way; read 15 min later.

**Bars, written before any drill, each with its bound.** (a) At least 17 of 20 concurrent pairs end as one counted group with corroboration >= 2 (reported with the 95% interval; a pass is not a claim past it). (b) **Zero counted links among the 100 near-miss pairs**: a pass bounds the false-link rate below 3% at 95%; one false link fails the drill. (c) `calls_first_attempt <= calls_baseline` on every flush (the log line carries both), and the drill window's total `calls_first_attempt` is reported beside the previous build's total over the same feed (reported, not a gate); `hold_moved_questions` is reported. (d) For each linked pair the read route answers the same `group_id` for both events, and each computer's next flush with a pending capture near the group offers one candidate with that group id; the route answer and the debug line (ids only) are read in one drill pass with no export between. (e) In the two-computer drill no component is `incomplete` or `conflicted` (`groups_incomplete` and `groups_conflicted` are 0) and every group has at most 2 events: a larger group would be a false merge; the histogram and maximum size are reported. With two computers only `groups_conflicted` can fail; `groups_incomplete` is covered by host test S4 (three computers), and cross-minter chains are tested only there. Reported with the bars: holds, `hold_requests`, `half_links`, `sameness_skipped_budget`, `sameness_starved`, `split_mass`, `too_large`. Calibration claim: [20261209T0714Z-g1-sameness-drill-meets-its-bars](../calibration/claims/20261209T0714Z-g1-sameness-drill-meets-its-bars.md).

## 12. Owner questions and residuals

**Owner questions (each with a default). Answer before the writer steps land.**

- **Q1 ANSWERED 2026-12-09: the owner said "i agree with event-merge wording and attribution writer"; the amendment below is approved and the goal file carries it. The question as asked:** The mission text this design cannot meet, in `docs/definitions/choir-learning-trust-2026-12-08.md`: the acceptance (`:52-53`) "one occurrence has one graph event with two origins, both computers are offered the same event id"; `finish.artifact` (`:50`) "one event id per occurrence across computers"; `must_preserve` (`:108`) "an event's or a story's identity does not depend on which computer saw it, and no existing event id is rewritten or deleted: old ids are kept as aliases"; the scope (`:125`) "two openers for one occurrence are reconciled by a merged_into edge, the earliest first-seen as canonical ... old ids are exported as aliases". This design keeps two events and links them. **Proposed amendment, replacing each of those four:** the acceptance reads "one occurrence has one group of linked graph events with two origins, and both computers are offered the same group id for an unchanged group, read in one pass"; `finish.artifact` reads "one group id per occurrence across computers"; `must_preserve` reads "no event id is rewritten or deleted; sameness is a retractable link, not an alias"; the scope's `merged_into` and aliases are **replaced by the same-occurrence relation (a retractable link asserted by both minting computers, read as a group whose id is the event of the smallest opener capture)**. **The id caveat, stated to the owner:** the group id can change when the group grows or splits; a reader holding an old id holds a valid event id, and a new read returns the group that event is in now. The alternative is a stored canonical pointer (section 1), which this design judges worse. **Default: no default.** **S1 may be BUILT in a lane before the answer; no step of this design lands or deploys before it.** After the answer the orchestrator's docs worker edits the goal file (S0 is that commit). The readers that stay per-event until G3 are in the table of section 5.
- **Q2 The excluded list.** The mission excludes "story merging and a judge inside the corpus service". This merges no story, and the corpus service judges nothing: it checks who minted what, a hash and whether rows exist; the only judgement is the computers' own Jev answer. Default: proceed.
- **Q3 Both minters must agree**, as an authority guard (not evidence). Default: yes.
- **Q4 Second looks never take an extra call** (section 7); a busy computer may starve, shown by `sameness_starved` at N = 30. Default: no extra call for second looks, ever.
- **Q5 Retraction** internal-only on the owner's word, final for its pair. Default: yes.
- **Q6 The hold** (at most 2 flushes; a wider loss window of about 3 min). Default: yes.
- **Q7 The bars of section 11**, including the calibration drill and the S2a step. Default: accept; N7 (the second paper computer) waits for them.

**Residuals.** R1 a race inside the embedder's lag or a failed export still splits, repaired only if both computers flush within 68 h. R2 a pair one side never asks stays a half link (a counted miss). R3 the two judgements are correlated; the mutual rule is an authority guard. R4 the second-look threshold is unproven until the calibration drill. R5 a group id changes as the group grows or splits. R6 no un-retract. R7 a retraction needs a person to notice; only the drill, a sample and G3 detect a false link. R8 same-computer splits (a changed doc hash) are not linked (`same_minter`). R9 wire copies overcount (step design R5). R10 no score moves before G3's audit. R11 a lost held capture is not re-queued. R14 a dense set of false links (a false clique) across three or more computers still merges; the two-computer drill cannot see it. R13 one wrong or adversarial link can withhold a correct group's count (denial; section 5; seen in `groups_conflicted` and `groups_incomplete`). R12 corpusd's cost per request: up to 1,000 openers times 12 neighbours resolved through the walk; INFERENCE, S1 counts statements per request and the drill reads them.

## 13. Findings answered

| Finding | Answer |
|---|---|
| round 2: s1-1, s1-2, B1, B4, B6, B8 | as before: section 7 schedule; section 1 no clock; section 5 walk; section 4; section 8; section 1 |
| r1 s2 B1 acceptance and the hash alternative | section 1 (group id, five-line analysis), section 5 reader table, Q1; S24 |
| r1 s2 B2 correlated judgement | section 1 (authority guard, not evidence); section 11 bound; R3 |
| r1 s2 B3, s1 3 calls and starvation | section 7 Calls; S16, S17, S18; Q4 |
| r1 s2 B4, s1 1 transitivity | section 5 conflicted, blast radius in 4; S4, S25; bar (e) |
| r1 s2 B5, s1 4 sample and threshold | section 11 n = 100, bound, grid, fresh confirmation; section 7 form and order, evidence |
| r1 s2 B6, s1 7 restart | section 7 Restarts (convergent sync, why a held capture differs, bound); S20 |
| r1 s2 B7 retries | section 7 Retries; S19 |
| r1 s2 N1, s1 5 stale `foreign_pending` | section 2: 10 minutes by the host clock; S22 |
| r1 s2 N2 bars (c), (d), hold accounting | section 7 `calls_baseline`; section 2 `hold_requests`; section 11 (c), (d); S21 |
| r1 s2 N3 retraction | section 4 credential, both directions; S28 |
| r1 s2 N4, s1 8 `ListEdgesFromAny` limit | section 5 `len(frontier)*64`, at-limit an error; S6 |
| r1 s2 N5 `too_large` alert | section 5 counter and log; S6 |
| r1 s2 N6 step notes | status: changes, S1 absorbs if frozen |
| r1 s2 N7 red ceremony | section 9 conjecture, protected surfaces, evidence class, heresy delta |
| r1 s2 N8 label independence | section 11: labeller is not the author, fixture builder or builder |
| r1 s2 N9 "membership true" | section 5 guest's reading |
| r1 s2 N10 error as absence | section 5 bound; S31 |
| r1 s2 N11 corpusd cost | R12 |
| r1 s1 2 owner's word and readers | Q1; section 5 reader table |
| r1 s1 6 hold bounds | section 2 loss window; `hold_lost_at_stop` |
| r1 s1 8 edge kind registered | section 3 registration; S27 |
| r1 s1 9 `different` rows | section 7: never exported; S3 |
| r1 s1 10 own captures crowd the 12 | section 7 `exclude_own`; S23 |
| r1 s1 11 write safety | section 3 primitives; S12 |
| r2 F1 `opened_by` not on the event | changes list item 5; section 1 group id; section 4 first check; S37 |
| r2 F2 calls bar, baseline with held captures | section 7 Calls (`calls_first_attempt`, second plan pass, hold moves a question); bar (c); S16, S35 |
| r2 F3 one group rule, transitive chain | section 5 group (complete, one per minter), `groups_incomplete`; S4; bar (e); R13 |
| r2 F4 Q1 text and goal-file lines | Q1 (finish.artifact, must_preserve, scope quoted with lines; id caveat) |
| r2 F5 S1 may be built, not landed | Q1; section 9 S0 row |
| r2 F6 calibration bound and pairs | section 11 (one judgement, 3 asks, pair choice, production composition, no-pass outcome) |
| r2 F7 `created_at` | section 2 hold recency; section 1 group id |
| r2 F8 bar (d) one pass | section 11 bar (d) |
| r2 F9 conjecture, trailers, S1 rollback, S20, drill feed, tests | section 9; section 8; S20; section 11; S33 to S37 |
| r2 F10 exact names | changes list items 1 to 5 |
| earlier: no undo of a wrong join | section 6 |
