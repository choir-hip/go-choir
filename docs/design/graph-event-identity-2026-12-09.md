# Event identity in the Autopaper object graph: join through the graph, sequential case (design, 2026-12-09, revision 4)

Standing: undecided | kind: wanted | settled-by: the design review's verdict and the owner's answers in section 11, then the deployed sequential drill of section 10

**Status: a proposal, not built.** Station G1 of [the learning and trust mission](../definitions/choir-learning-trust-2026-12-08.md). No code.

Revision 2 CUT revision 1 (history `1fab5725e`) to steps 1 and 2; merging is deferred (section 9). Revision 3 closed round 3. Revision 4 closes the delta round (seat 1 with file access, seat 2 text only) under the orchestrator's rulings A to G (section 13). It adds no mechanism beyond the rulings and the earlier rulings, and the list is complete, so each is seen:

- the per-request event cap of 1,000 and closure batching (section 6);
- the neutral `eventID` package (section 2);
- the per-chunk R6 comparison (section 6);
- the `p` in [0.92, 1] check and the `first_seen` clock-skew `pending` (4.1);
- every 404 keeps items pending (4.1);
- the owner-pool index, commit 1d (4.2);
- host completion of a claim without its edge (section 3);
- the guest's three-way reading of `unknown_event` (section 6, ruling B);
- the per-event `corroboration` field of the read route (4.3, 5);
- tentative graph joins write nothing (section 6, ruling C);
- a paged claim list for purge (section 8).

Every file:line was read in lane `g1-step1a` at `299768962` on origin/main `8e5615e7f` (earlier rounds at `f73c5ed0c` and `8e5615e7f`); a guess is marked INFERENCE or UNVERIFIED. The sibling design is
[G2a](graph-attribution-edges-2026-12-09.md), read at `8d4df8739` (accepted); its names are used exactly: `ReadAttribution`, the resolution object, `DeleteEdgesFrom`.

## 0. What this covers, what it does not, and what it delivers
1. **Covers:** the graph's event kind and its in_event membership, one export route, one read route, the neighbours route's owner scope with graph events inline, the guest's export at the flush's tail, graph events as candidates in the flush's existing Jev question, the mirror row and the local counted membership on a join, account purge.
2. **Delivers sequential identity only.** A computer whose flush sees the other computer's already exported event joins it. **The concurrent case stays two events** until the merge design lands: both computers mint before either export is visible. With two newsrooms this is likely common, so the second paper computer (N7) goes no further than its drill rehearsal before the merge landing (Q2). The station's first acceptance clause ("one identity however many computers saw it") is **read as sequential** here, not met for the concurrent case; it is proved on the sequential drill (section 10).
3. **The id hash does not change, and the premise is pinned by a test in the layer that owns the queue.**
   - A capture id has no computer in it (`sourcegraph/captures.go:171-172`). The loser of a simultaneous create gets `created=false` and is `Repeated` (`:229-239`); corpusd creates through `InsertObjectIfAbsent`, `objectgraph_store.go:189-196`, `ON CONFLICT DO NOTHING`.
   - `New` captures alone enter `Captured` (`:244-246`). The three queue sites feed on `Captured` only: `agentcore/source_schedule.go:283` (`report.Captured`), `researchtools/poll_source.go:115` through `tool_profiles.go:390` (`report.Captured`), `researchtools/read.go:173-187` (`len(written.Captured) > 0`).
   - So one capture is opened by at most one computer. `eventID(computerID, capture)` (`event_layer.go:296-299`) never names one capture twice, and an owner-and-capture hash would deduplicate nothing.
   - **The premise test** (F2, step 1a, package `sourcegraph`, no guest path, built in this lane as `internal/sourcegraph/captures_only_new_test.go`): two writes of one item, one by the lookup branch (`:181-185`) and one that loses the race on the insert branch (`:233-238`, forced by a graph wrapper whose `GetObject` misses an existing object, so the test is deterministic); exactly one result holds the id in `Captured`, the other in `Repeats`. Mutation: a `Repeated` item is appended to `Captured` at `:237`.
   - Its guest half (F2b, step 2): a poll or read whose items are all `Repeated` queues nothing at the three sites; mutation: a site queues from `Repeats`.
   - A changed doc hash is a new capture id (F45: two events, a premise, not a mutation of this design). A forked or restored computer under a new id exports its old captures as `not_callers_capture` (F30) and mints only for captures it creates, so an occurrence whose creating computer never exported has no graph event (R1).
4. **Instruction items found wrong against the code:** (a) a `published_by` edge exists only when G2a resolved a key; an unknown has no edge, so the count reads `ReadAttribution`, never the edge or the object (section 5). (b) G1 needs no `PutEdgeUnchecked`: both ends of an `in_event` exist when the edge is written, so `Service.PutEdge` (`service.go:182-217`) works. (c) G2a's stored basis is `host_computed_from_guest_address`; this design uses G2a's word.

## 1. What the code gives us (read at `8e5615e7f`)
| Fact | Where |
|---|---|
| Corpusd's store is `ObjectGraphStore`, **durable only**: `objectgraph.Config{Durable: ogStore}`, so `storeFor(StoreTypeMemory)` is the nil memory store; a new row must say `Store: StoreTypeDolt` | `cmd/corpusd/main.go:270-273`, `service.go:255-260` |
| `InsertObjectIfAbsent` is `ON CONFLICT DO NOTHING` and says whether it inserted; `PutEdge` is an upsert that resets `tombstone` and keeps `created_at`; an edge id hashes (from, to, kind, metadata) | `objectgraph_store.go:189-226,396-418`, `object.go:218` |
| `GetObjects` builds ONE `IN (?...)` list, unchunked (the protocol allows 65,535 parameters, fewer once others are bound); `ListEdgesFromAny` the same and **ends in `LIMIT NormalizedLimit(limit)`, and 0 means 50** | `objectgraph_store.go:262-268,466-481`, `memory_store.go:105-109` |
| `proj_capture_index` is a best-effort projection; the capture OBJECT's metadata holds `canonical_url`, `title`, `fetched_at` | `capture_index.go:202-218`, `web_capture.go:18-35` |
| Vector eligibility reads the capture OBJECT: web_capture, not tombstoned, not superseded, `owner_id` and `computer_id` equal the vector's, no private label | `vector_worker.go:1122-1124` |
| The neighbours route filters `owner_id = ? AND computer_id = ?`; a guest is admitted only when bound to exactly that pair; `vectorExactMaxRows` is a var (100,000), past it `state` is `approximate`; index `idx_vc_scope_day (owner_id, computer_id, day)` | `vector_neighbours.go:183,342,402`, `authority.go:75-95`, `objectgraph_handlers.go:379-381`, `vector_search.go:60`, `vector_store.go:96` |
| The object-graph routes are registered on `ObjectGraphHandler` in `RegisterObjectGraphRoutes` (the neighbours route at `:27`); `requireInternalOrBoundGuest` and the object store live there | `objectgraph_handlers.go:19-27,379` |
| `og_edges` has no foreign key, indexes on `from_id` and `to_id`; purge deletes only `web_capture` objects and leaves edges; **`PurgeAccountData` itself stops no computer and checks none stopped**; the account-delete runner stops them when the deletion is requested, runs the data purge 72 h later, and destroys them after it (section 8) | `corpus_schema.go:115-125`, `account_purge.go:236-302,679`, `accountpurge/runner.go:231,532,536` |
| Corpus deletes are `DeleteObject` at purge and takes only; the retire projection is the guest store's | `account_purge.go:302`, `takes.go:700,722`, `store/object_retire.go:137-141,205` |
| `eventID` = `"ev-" + hex(sha256(computer \0 opening capture)[:10])`; tentative memberships (p 0.5 to 0.92) never count; local rows are once-written | `event_layer.go:296-299,724,77-78`, `store/world_event.go:71-104` |
| A flush plans its calls once (`planJevCalls`, `:358-380`); each chunk is re-prepared at run time by `eventPrepareChunk` (`:530-548`), which can still split or drop summary and candidates. The index loads at most 10,000 events and 20,000 memberships; nothing resolves at boot | `event_layer.go:32-35,85-86,358-380,480-512,530-548` |
| **A join writes a counted membership locally through the existing decision path**: `resolveEvents` resolves the target view, mints (`PutWorldEvent`, `:733`) only when there is none, then `writeMembership` (`:772-776`) calls `PutEventMembership` with `target.ev.EventID`, `Tentative:false`, `P`, `Model` | `event_layer.go:326,700-760,772-790` |
| `in_event` is registered (`registry.go:378`), **already read** by the ready list, which returns the edge's `to` as the neighbour's `EventID` (the test fixture uses `obj:choir.event_projection:o1:ev1`); written by nothing. **No Go or script consumer of that field exists in the tree** (section 10, 1b) | `capture_ready.go:81,247,481-483`, `capture_ready_test.go:264-277` |
| A registered object kind with no production literal fails `TestEveryRegisteredKindHasAWriter`; `Reserved` plus a literal fails it too; edge kinds are not writer-checked. **A Reserved kind must have the Autoradio writer and a corpusd-owned kind the corpusd writer, so a Reserved corpusd-owned kind cannot exist** and neither gate is loosened; the two new kinds are in no Go file | `registry_coverage_test.go:264-275`, `writer_gate_test.go:25-29,42-44` |

## 2. The decision
**Identity by joining through the graph.** Each computer exports the events it minted and its counted memberships to the corpus service (custodian; mechanical; never judging). The flush's neighbours request is widened to the owner's captures and returns each neighbour's graph event inline, so the one Jev call sees cross-computer events among its candidates and may join at p >= 0.92 (`eventJoinP`, `event_layer.go:77`). Sameness stays a guest judgement (`basis: guest_asserted`).

**Two id forms.** `event_id` is the guest form `ev-<20 hex>`; the graph object id is `BuildCanonicalID(choir.event_projection, owner, StableSuffixFromKey(event_id))` (`object.go:124,214`); the owner is part of the id. Keys of `graph_events`, the mirror row, claim bodies and export items use `event_id`; edge ends and claim object ids use graph object ids. A route returns `event_id` and never an object id (F39), **except** that the ready list's `EventID` is the object id (`capture_ready.go:481-483`; F24).

**The eventID formula moves to a neutral package both sides import** (one exported function; a golden id pins it; INFERENCE which existing package, the builder names it): the host recomputes it, so the two copies cannot drift.

## 3. Data model, custody, and the write order (corpusd, Store B)
| Thing | Kind | Id | Carries |
|---|---|---|---|
| Graph event | object `choir.event_projection`, key `event_id`; custodian `OwnerCorpusd`, the object's `owner_id` is the tenant | section 2 | `event_id`, `headline` (host-derived, <=300 runes), `first_seen` (guest clock), `recorded_at` (corpusd clock), minting `computer_id` |
| Claim | object `choir.event_claim`, key `member:<capture_id>` | from owner and key | the one attachment of a capture: target `event_id`, `p`, `basis: guest_asserted`, `decision_id` (`event_layer.go:553-556`), `claimed_origin` (<=100 runes, counts for nothing), `computer_id`, `recorded_at` |
| Membership | edge `in_event`, capture to graph event | `BuildEdgeID(capture, event, kind, nil)`: no metadata in the id | the live membership; the claim holds its fields |

Both kinds are registered **in step 1b, in the same commit as the routes that write them** (a Reserved corpusd-owned kind cannot exist, section 1), with `Store: StoreTypeDolt`, `IdentityMode: IdentityExternalKey`, `Owner: OwnerCorpusd`, the writer corpusd and no `Reserved` mark, and the custodian claim in `internal/kernelservice/kernelservice.go` (the registry load fails on a kind with none). Edges carry no metadata so a retry cannot make a second edge. **Append-only:** nothing tombstones or rewrites a claim, edge or event; only an owner's purge deletes them (section 8). There is NO undo of a wrong join (R3).

**Write order for one membership, and completeness (R2).** The route (1) checks the item (4.1) including that the target event exists, before any write; (2) `InsertObjectIfAbsent` the claim; (3) if it existed, compare targets: same event goes on, a different event is `conflict` (but see completion below); (4) upsert the edge from the claim's content; (5) answer `written` or `existing` only after step 4. **A membership is complete only when claim AND edge exist.**

**Host completion (round 3, seat 2 B2).** When an export or a read touches a capture whose claim exists and whose edge to the claim's own target does not, the host writes that edge (idempotent, same id, from the claim's fields) before answering, so repair needs no crash, restart or guest state. The guest's different request is still `conflict` against the claim.

**What completion reaches (seat 2 c).** It runs only for captures an export or a read names. The guest's first-flush read names at most the newest 20,000 local memberships (section 6); a claim past that cap is named by no flush and is completed only by a targeted read (F72). It is otherwise bounded by `export_past_cap`, not repaired.

A claim whose edge cannot be written (its event object is gone) stays, and the stats read counts it (`claim_without_local_membership`); no undo here. Only the claim's own fields are used: nothing new is decided. The event row is `InsertObjectIfAbsent` too. Tests run on the Postgres-backed store (a skipped DB test is a failure).

**Custody (Q1; default in force).** Nothing the guest computes counts. The count (section 5) takes a member's key from G2a's `ReadAttribution`, never from the guest's wire tag. `claimed_origin` is stored, counted for nothing. **Precondition for G3: no score moves on a count before G3's re-fetch audit exists.**
Nothing here reads the count for a decision; the stats route and the drill read it.

## 4. The routes (registered on `ObjectGraphHandler`, `RegisterObjectGraphRoutes`, `objectgraph_handlers.go:19-27`, beside `HandleCaptureNeighbours`)
### 4.1 Export: `POST /internal/platform/graph-events` (new; `types.GraphEventsPath`)
Auth: `requireInternalOrBoundGuest(r, owner, computer, false)`, which is `requireInternalOrBoundGuestWrite` (`authority.go:81-95`): the guest bound to exactly the owner and computer the body names, or an internal caller (`trustedInternalCaller`: transport, marker and the host credential, `authority.go:70-73`; so the host services that hold that credential, not a list this design can enumerate: UNVERIFIED which). **Mechanical integrity checks apply to every caller, internal included.** Body, 1 MiB cap, no validate-only mode:
```
{"owner_id","computer_id",
 "events":[{"event_id","opened_by","first_seen"}],              // events this computer MINTED only
 "memberships":[{"capture_id","event_id","p","claimed_origin","decision_id"}]}   // counted members only
```
Not sent: headline, outlet, `follows`, titles, `role`. At most **1,000 events and 1,000 memberships** a request; more is a 400 and the guest batches. Over-cap fields (ids 128, `claimed_origin` 100 runes) refuse that item `refused:too_long`. **Per-item outcomes:** `written`, `existing`, `conflict` (with `existing_event_id`), `unknown_event` (the target event is not on the host for this owner), `pending` (retryable), `ineligible`, `refused:<reason>`; 200 with a list; 400 only a malformed envelope; 403 wrong binding; 503 store failure (never "nothing to do"). Events first, then memberships; a membership whose event is in the same batch resolves. Checks per item:
- **Ownership reads the capture OBJECT, never `proj_capture_index` (R1)**, in chunks of 1,000: its `owner_id` and `computer_id` equal the body's, else `refused:not_callers_capture` (terminal). An object not yet readable is `pending`. A missing projection row changes nothing (F58).
- Eligibility: web_capture, not tombstoned, not superseded, no `types.LabelOwnerPrivatePrefix` (the Go twin of the vector predicate; F32), else `ineligible`. Eligibility is read before the edge write and not again: a capture made ineligible between is complete (R9).
- **`p` must be in [0.92, 1]** (`eventJoinP`), else `refused:bad_p`: a sub-threshold or tentative `p` never counts (F70).
- A minted event: `event_id` must equal the shared function's `eventID(computer_id, opened_by)` and `opened_by` must be the caller's own eligible capture, else `refused:bad_event_id`. The host stores the headline from that capture's stored `title`, clipped to 300 runes (R9). `first_seen` after the host's clock plus 5 minutes is **`pending`** (the host's clock moves; resent at most 3 flushes, then given up for the process; it is not terminal data loss).
- **Every event lookup is owner-filtered (R4):** the target object id is computed from the BODY's owner, so another owner's id is `unknown_event`, checked before any claim is inserted (R10). A same-owner foreign-minted event is a valid target. A non-minter cannot write an event row.
- No outcome for an item means **pending**, never written. A 404 of any kind keeps every item pending (a Go-mux 404 with a plain body is logged once per process as "old corpusd", a JSON `apiError` 404 every time: a log distinction, not a safe detector); items export after the host upgrades (F57, F76).

### 4.2 Neighbours: additive fields on `POST /internal/platform/captures/neighbours`
The request gains `"scope":"owner"`; absent is today's computer scope and bytes; **any other value is a 400** (R11; compatibility for old callers, not a switch: every new guest sends it). Answer for owner scope only:
```
"scope":"owner", "incomplete_ids":[<asked ids>],
"graph_events":{"<event_id>":{"event_id","headline","first_seen","last_seen","members"}},
"neighbours":{"<id>":[{"capture_id","score","event_id"?}]}      // event_id for a neighbour with a complete membership
```
- The pool is `v.owner_id = ?` with the owner from the guest's binding; asked ids stay this computer's (`vector_neighbours.go:402`).
- A neighbour's event is read by EDGE: `in_event` edges from the neighbour ids (**`ListEdgesFromAny` with an explicit limit of at least the chunk size, and a result that reaches the limit is an error, never a silent cut; F79**), then the event objects, `last_seen` and `members` from one grouped query on `idx_og_edges_to`. Only a headline is inlined (no titles, no outlets): **graph candidates are weaker evidence than a local candidate** (R10), and a wrong join has no undo (R3).
- **Bounds apply to the whole answer (R5):** asked ids in request order until the answer would pass 16 MiB or 5,000 events (the client reads 32 MiB, `capture_neighbours.go:57`); the rest go in `incomplete_ids`, which the guest reads as unknown, never as no neighbours. The request count is `ceil(asked / 5,000)`, not one.
- **Chunking.** `GetObjects` runs in chunks of 1,000 ids (every caller gains; F62). **Statement cost (seat 1's count, UNVERIFIED until F19 counts it):** about 60 edge statements per 5,000 ids on the first flush, plus up to 4 reads.
- Pool cost: a wider pool raises `filtered` toward `vectorExactMaxRows`; past it `state` is `approximate`. **Decided before step 2, not a build note:** the lead reads the plan of the owner pool against the paper's data (section 10, read only); if it leaves `idx_vc_scope_day`, a commit 1d adds `(owner_id, day)` and step 2 waits for it.

### 4.3 Read: `POST /internal/platform/graph-events/read` (new; same auth as 4.1, 5,000 ids a request)
**Every id is owner-derived or owner-checked (B1).** Auth binds the body's `owner_id` and `computer_id` as in 4.1. `{"capture_ids":[...]}`: each id's capture
OBJECT must have `owner_id` and `computer_id` equal to the body's, else the id answers `absent` (the same answer as a missing one: no existence oracle); an owned capture answers `complete` (claim and edge exist; **host completion first**, section 3), `incomplete` or `absent`. `{"event_ids":[...]}` computes each object id from the body's owner, so another owner's id answers `unknown`; an owned event answers `{"event_id","state":"found","members":n,"corroboration":c}`. **`corroboration` is the surface the drill reads for "two counted keys" (seat 2 d):** step 1b answers it as the fixed string `"unavailable: attribution not landed"`, step 1c as the number of section 5. `{"stats":true}` counts only the body's owner (a bound guest cannot name another; an internal caller names any owner): events, claims, edges, `claim_without_local_membership`, and the count of section 5. The stats `count` is the same fixed string in 1b and the same number's total in 1c (a tested answer, not a switch; F81).

## 5. The count and the paper's own key (step 1c)
Corroboration of an event is **the number of distinct publisher keys among its complete members whose `p >= 0.92`, excluding members whose key is the paper's key** (a SET exclusion: two non-paper keys count 2; no paper member leaves the number unchanged; B4). A member's key is read through G2a's **`ReadAttribution(ctx, captureID)`**, never the resolution object or edge directly: `resolved` gives its key; `unknown` counts nothing though the address has a key; `not_attributed` (no resolution object: every old capture, G2a does not backfill) falls back to `outlet.PublisherKey(stored canonical_url)`; an **error is an error**, the count answers `unavailable`, never 0. `ReadAttribution` already excludes `own: true` and a key equal to `PublisherKey(public base URL)`; the host applies the same exclusion to the fallback key. If the paper's key is empty, the count answers `unavailable` (F10). **No wire fold until G2b:** copies of one wire story count as several keys (the graph count OVERcounts against the guest's local `corroborated()`, `event_layer.go:158,301-321`), and `PublisherKey` is stricter than `outlet.Of` (`outlet.go:29-32,71-77`). Keys are read with chunked reads (one statement per 1,000 members, F64). A correctness refusal, not a gate.

## 6. Guest changes (step 2; `internal/agentcore`, `internal/researchtools`)
**Export at the flush's tail.** After each `resolveEvents` in `drainEventQueue` (`event_layer.go:1184-1189`) the flush sends its export. A failure is logged with a reason distinct from "nothing to export" and retried at the next flush only: no loop, no timer, no model call. Per-item state is in memory and re-derivable from the local store.
**What "terminal" means:** only an item the host refused for a reason that cannot change (`not_callers_capture`, `bad_event_id`, `bad_p`, `ineligible`, `too_long`); it is counted and not resent **in this process**. `pending` (an absent capture, a clock skew) is resent at most 3 flushes, then given up for this process and counted `export_gave_up`. A `conflict` is terminal, counted `export_conflict`, logged with both event ids.

**`unknown_event` has ONE rule (ruling B; seat 2 blocking 1, seat 1 finding 1).** The guest reads it by what its own request says about the membership's target event, three cases:

1. **Waiting.** The target is an event this computer minted and its event item in the same response answered `pending` (clock skew, an absent `opened_by` capture). The membership WAITS: it is not an error and not counted as one. It is re-sent with its event at the next flush, and both are given up together under the event's 3-flush cap (`export_gave_up`).
2. **Closure bug.** The target is an event this computer minted whose item the host answered `written` or `existing` in this process, or an earlier request of it, and the membership still answers `unknown_event`. That is the bug counter `export_closure_bug`, logged with both ids, and it is not retried.
3. **Foreign target.** The target is another computer's event (no event item was sent: the flush read it on the host) that the host no longer has (purged, or lost to a snapshot restore, the R2/F33 outcome). It is retried at most 3 flushes, then terminal for this process, counted `export_foreign_event_gone`. The local membership and mirror stay.

**Interplay with the read-based requeue:** the next process's first flush re-derives its queue from the local store and `read` (below), so an item given up for the cap is asked again once per process and a refused one is re-refused once per process: bounded, never a loop.

**Closure batching (seat 1 blocking 1).** The export is sent as a closure: memberships newest first, each membership with the minted event it needs. A membership whose minted event would not fit the request's caps (1,000 events, 1,000 memberships) waits for the next request. A membership to a foreign (joined) event needs no event item: the event exists on the host because the flush read it there.

**Per flush: at most 2 requests, so at most 2,000 memberships with their closure of events** (about 2 memberships per event: the event cap never binds before the membership cap); the rest stay queued. So an own-event membership answers `unknown_event` only in case 1 (its event pending) or case 2 (a bug) above, never as a normal retry path (F69, F60, F83 to F85). A backlog of 20,000 memberships drains in 10 flushes that have a queue.

**How a flush learns what the graph lacks, and what it costs (R3).** Nothing exports at boot (`event_layer.go:32-35`; F14). The first flush after a process start is **bounded recomputation of a convergent sync, not the resumption of a queue**:

(a) from the local index (capped 10,000 events and 20,000 memberships, `:85-86`) take the counted memberships and minted events, ask `read {capture_ids}` in groups of 5,000 (at most 4 requests, a read completes what the host began), and queue those not `complete`;

(b) every later flush asks `read` for the newest 1,000 local memberships (one request).

A quiet computer with a failed export retries only at its next flush with a queue. **Local memberships past the index caps are never exported and counted `export_past_cap`** (F36 asserts it; with 25,000 the oldest 5,000 are lost, R2). A corpus restored from a snapshot is repaired only for the index-capped window and the backlog, by the next process's first flush; older data stays unexported (R2).

**Owner-scope ask and graph candidates.** `eventNeighbours` (`:858-909`) sends `scope:"owner"`; a response without the `scope` echo is an old corpusd and the flush runs as today. `eventShortlistFor` (`:480-512`) maps a neighbour with a graph `event_id` and a `graph_events` entry to a graph `eventView` (a headline only; it takes one of the 3 vector slots by score, may displace a local neighbour: `mapped_graph`).

**A neighbour from another computer whose `event_id` is already in `idx.events` (an event THIS computer minted) resolves to that local view, not a second alias**: one event is never offered twice (`mapped_local`; F3, F77). For an asked id in `incomplete_ids` the flush offers NO graph candidate to that question (`graph_incomplete`); a neighbour whose `event_id` has no `graph_events` entry is never offered (F40).

**No extra call (R6), per chunk.** The flush plans its calls once (`:358-380`), once with graph candidates removed and once with them, keeping them only if the count of calls is the same. **But each chunk is re-prepared at run time (`eventPrepareChunk`, `:530`) and can still split or drop its summary or candidates, so the keep-or-drop is applied per chunk** at that preparation (no model call).

Prepare the chunk with and without graph candidates; keep them only if the with-graph preparation neither splits nor needs a fallback (summary dropped, candidate dropped) the without-graph one did not, and `jevbudget.Fits` holds. Otherwise drop them for that chunk and count `graph_dropped_budget`, naming `jevbudget.Limit(state, questions)` (the vendor limit, [SYSTEM1.md](../reference/SYSTEM1.md) section 3.3; not a quota of ours) (F18, F63, F80).

**A join writes a mirror row AND the local counted membership (B3).** When the flush joins a foreign graph event it (1) writes a `store.WorldEvent` under the local computer with the graph's `event_id`, headline and `first_seen`, plus an additive `Mirror` field naming the minting computer (`ogDecode` is a plain `json.Unmarshal`, `graph_store.go:341`: old readers ignore it; `PutWorldEvent` is once-written, `world_event.go:77-104`), registers the view in `idx.events`, then (2) writes the counted membership through the existing decision path, `writeMembership` (`event_layer.go:772-776`): `PutEventMembership` with `EventID` the graph's `event_id`, `Tentative:false`, `P`, `decision_id`. The export sends that membership; without it the second origin never reaches the graph. A mirror is never exported as a mint and counts against the index caps (F20, F29, F75).

**A tentative graph join writes nothing (ruling C; seat 1 finding 2).** `resolveEvents` today writes a tentative membership for a tentative target (`event_layer.go:709-715`, `writeMembership(..., tentative=true, ...)` at `:772-776`). For a local view that is a local-only row and stays. For a GRAPH candidate it would write a membership naming an event with no mirror, so the guest skips that branch when the tentative view is a graph view: no membership, no mirror, the capture stays unresolved as a tentative-only capture does today for the export's purposes. Tentative stays a local-only notion in this design (F86).

## 7. Seam with G2a (read at `8d4df8739`, accepted)
G2a **commit 1** (no writer: `outlet.PublisherKey`, `DeleteEdgesFrom(ctx, fromIDs []string, kinds []EdgeKind) (int64, error)`, `PutEdgeUnchecked`, its `Reserved` kinds) is the dependency of step **1b** (purge calls `DeleteEdgesFrom`). G2a **commit 2** (the writer: `internal/sourcegraph/attribution.go`, the resolution object, `ReadAttribution`) is the dependency of step **1c**, the only step that needs it. 1a and 1b do not wait for the writer. G1 uses these and defines none of them; G1's registry rows are disjoint lines of `registry.go`. The key function's rules and the wire fold (G2b) are G2a's.

## 8. Purge, retention, authority
**Retention.** The new kinds and edges are exempt from time-based retention (the only corpus deletes are purge and takes); F15 writes the rows with an old `created_at`, runs every retention and sweep entry the host has, and expects them present.

**Purge, owner-scoped and re-runnable (B5, Q4, ruling D).** The kinds are not in `accountKeptKinds` (`account_purge.go:217`). Purge of owner X, in this order:

1. list X's `choir.event_claim` objects in pages with an explicit limit and a cursor (a new paged query by owner and kind in `objectgraph_store.go`, INFERENCE: the builder names it; limit 0 is never passed, it means 50); the capture ids are the claims' `capture_id`s;
2. `DeleteEdgesFrom` those ids for `in_event` (`DeleteEdgesFrom` is G2a commit 1);
3. delete X's claims;
4. delete X's events LAST.

Edges are found from the claims only. The to-side derivation of revision 3 is dropped as dead weight: a claim is inserted before its edge (section 3), nothing deletes a claim but purge, and no take produces a claim-less edge, so there is no fixture for one. A crash at any point leaves the claims listable until step 3 finishes, so a rerun completes; counts go in `AccountPurgeCounts`; `RemainingByKind` shows none; nothing of owner Y changes. F74 builds an event with more than 50 members (a default-limit list loses members) and crashes after each step and reruns.

**Race and computers (seat 1 11; seat 2 f; found in code at `299768962`).** `PutEdge` upserts and resets the tombstone (`objectgraph_store.go:396-418`), so an export in flight during purge can resurrect an edge. `PurgeAccountData` stops no computer and checks none is stopped (`account_purge.go:236`). The account-delete flow, though, does stop them: when a deletion is requested the runner calls `StopComputers` (`accountpurge/runner.go:231`, `Host.StopComputers`, `host.go:95-96`, vmctl `HandleAccountStop`, `account_deletion.go:396`); the data purge runs only after the 72 h grace (`runner.go:389-395`, `PurgeEligible`) and BEFORE the computers are destroyed (`runner.go:532` data, `:536` computers). So the ruling's premise that the computers are deleted before the data purge is not what the code does: they are stopped at the request and destroyed after the data purge.

What stays UNVERIFIED: that `AccountStop` leaves them stopped for the whole grace (a cancel restores the account) and that a failed stop blocks the purge (`assertPending` returns the error, `purge` at `:416` does not re-check it). R11 therefore narrows but stays: a resurrected edge needs a computer that was restarted during the grace. It is **a purge gap the owner should see** (Q6; default: accept for this station), pinned by F82.

**Authority.** Step 1 widens what a bound guest may read: its owner's other computers' capture ids, scores and event headlines (the same principal; an auth-scope change, named in the trailer). Internal callers may name any owner (the host-credential tier, as today). Different owners are strangers: no read, no join (F61, F71). **Precondition:** a second paper computer is created under the paper's owner id (`vmctl/ownership.go:2933-2945`) or G1 does nothing for it. Residual trust: a compromised computer of the owner can attach its own captures to any event of the owner (the host checks ownership, eligibility and event existence, not similarity); G3's audit answers for counts.

**How the guest reaches the corpus service (ruling F; code at `299768962`).** Directly, not through the proxy. The guest's `CorpusdURL` comes from `CHOIR_PLATFORM_URL`, set from the kernel command line (`nix/autoputer-vm.nix:547`, `provideriface/config.go:117`; the 8082 default is the dev case), and `CorpusdCaptureSink` posts to that base plus the path (`researchtools/capture_neighbours.go:57`, `capture_sink.go:37`); corpusd serves port 8086 and binds the guest by its tap address in `requireInternalOrBoundGuest`. The proxy's allowlist (`proxy/guest_authority.go:99-170`) is not on that path: it refuses any guest POST that is not one of its listed paths, and `/internal/platform/captures/neighbours` is not listed, so the neighbours call that works today cannot be using it. **No proxy entry is needed for the two new routes.** The other path is the relayed one: a guest of a computer moved to another site reaches home through `siterelay`, default deny (`siterelay/routes.go:83-135`, only `prefix("/internal/platform/captures", ...)` covers captures). The two new paths need entries there and rows in `guestCalls` of `siterelay/routes_parity_test.go`; that test's scan fails only when a GUEST package names the route (`:239-268`, `:320-337`), so the entries belong to **step 2**, with the first guest sender, and not to 1b (the `types.GraphEventsPath` constant alone does not trip it; UNVERIFIED until step 2 runs it). `host:internal/siterelay/` is on the guest-security list (`nix/guest-security-surfaces.txt:126`).

## 9. Deferred to the merge design (G1's next design, its own reviewed landings, readers first)
Nothing about merging is registered, read or written here: no `merged_into` edge, resolver, `choir.event_alias`, merge question, conflict hint, `merges` items or `unreconciled` diagnostic. The frequency of concurrent duplicates is therefore not measurable by this design (R4). It must answer:
1. **Chains:** no read cliff that turns a resolvable component unresolved; walk to the sink with a visited set; test the over-limit read.
2. **Round 2 seat 1 findings 1 and 2** (the merge question and its authority; text not given to this reviser, UNVERIFIED which clauses).
3. **Cross-computer merge authority:** both minters, host-verifiable proximity, or no cross-computer merge in counts until G3; a false-merge test.
4. **Step 3 against an old host:** a capability echo or per-item `unknown_kind`; a missing merge outcome is pending, never success.
5. **`choir.event_alias`:** local table or graph kind, custodian, schema, step, rollback; the events API field.
6. The merge bar, headroom beyond R6's rule, undo of a wrong join, the retrieval residual, registry rows with writers, the concurrent drill and its bar (N7 waits).

## 10. Landing, class, and the deployed drill
**Class: red overall, but 1a is yellow (ruling G).** Not touched: Texture, tape, checkpoint, vmctl, gateway, run acceptance, deploy routing; no new model call. Each behaviour commit: `Ring-Expedite`, a change entry, corrections to `docs/current-architecture.md` and `docs/system-map.md`, and `scripts/check-guest-security-epoch --base origin/main`; `Security-Effect`, never a review trailer the author wrote.

**The guest-security list** (`nix/guest-security-surfaces.txt`) names `internal/agentcore/`, `internal/platform/authority.go`, `objectgraph_handlers.go` and `guest_reach.go`, and `internal/siterelay/` (`:126`); not `internal/objectgraph`, `kernelservice`, `sourcegraph`, `researchtools` or `account_purge.go`.

| Step | Class | Needs |
|---|---|---|
| 1a premise test | yellow | nothing |
| 1b kinds, routes, read, purge | red | G2a commit 1 (1a is not needed for rows: it registers none) |
| 1c the count | orange | 1b, G2a commit 2 |
| 2 guest | red | 1b; 1c for the drill's count; the 4.2 index decision |

### Step 1a (premise test; yellow)
**Adds:** the only-New premise test `internal/sourcegraph/captures_only_new_test.go` (built, with a fixture graph whose `GetObject` misses an existing object) and this design. **It registers nothing** (ruling A): a Reserved kind must have the Autoradio writer and a corpusd-owned kind the corpusd writer (`writer_gate_test.go:25-29,42-44`), so a Reserved corpusd kind cannot exist, no gate is loosened and no kind is held under another desk's custody.

**Tests:** F2 (the lookup branch, the lost-race branch, and that the fixture really misses the lookup). **Mutation:** a `Repeated` item is appended to `Captured` at `captures.go:237`. **Proves alone:** the premise that one capture has one opener. No acceptance clause. **Dependency:** none. **Class:** yellow (a test and a document). **Guest-security trailers:** not triggered (no listed path). **Rollback:** revert; nothing is registered or written.

### Step 1b (registry kinds with their writer, routes, claims, edges, read, purge; no count; red)
**Adds:**
- the registry rows of `choir.event_projection` and `choir.event_claim` in `internal/objectgraph/registry.go` (`Store: StoreTypeDolt`, `IdentityMode: IdentityExternalKey`, `Owner: OwnerCorpusd`, writer corpusd, **no `Reserved`**) and their custodian claim in `internal/kernelservice/kernelservice.go`, in the same commit as the Go literals the routes write (the coverage test passes because the writer names the kinds);
- `internal/platform/graph_events.go` (export and read handlers, host completion, the per-event `corroboration` field answered as the fixed unavailable string) and the two route lines in `RegisterObjectGraphRoutes` (`objectgraph_handlers.go:27`);
- the `scope` field in `vector_neighbours.go`, with `capture_ready.go` unchanged;
- chunked `GetObjects`, the explicit-limit `ListEdgesFromAny`, the paged claim list in `objectgraph_store.go`, the purge steps of section 8 in `account_purge.go`;
- the neutral `eventID` function and `types.GraphEventsPath`.

**Not in 1b:** any proxy allowlist entry (none is needed, section 8), any siterelay entry (step 2).
**Tests (every one passes in 1b):** F1, F12, F15, F16 (host half), F17, F19 (host half), F22, F24, F30 to F35 (host half of F35), F38, F39, F40 (host half), F42, F45, F58, F59 (host half), F61, F62, F65, F67 (host half), F70 to F72, F74, F79, F81 (the fixed answer), F82. F57, F60 and F78 are guest tests and are not in 1b. **Proves alone** (fixtures, no guest): the export, read and purge behave per 3, 4.1 to 4.3 and 8, including a crash between claim and edge and a read outside any window (F59, F72); of the acceptance only the **host half of the first** ("one graph event per occurrence, claims and edges, one owner").
**Dependency:** G2a commit 1. **Class:** red (registry kinds, a guest-reachable write route, the neighbours owner scope, purge: ruling G). **Guest-security trailers: triggered** by `objectgraph_handlers.go` (and `authority.go` or `guest_reach.go` only if edited); the neighbours route stays byte identical without `scope` (F16). **No file under `internal/agentcore`, `internal/researchtools` or any guest path changes.**

**The ready list's `EventID` (seat 2 e; code read).** `capture_ready.go:481-483` sets `rn.EventID = e.to`, the `in_event` edge's `to`, which is the graph object id; the field is `ReadyNeighbour.EventID`, `json:"event_id"` (`:81`). Nothing in the tree reads it: no Go caller sends `ready:true` (`ReadyList` is asked only through `vector_neighbours.go:89,479`; the guest's query type carries no `Ready`), `scripts/proofs/entity-e2-deployed.sh:64-74` reads only counts from the ready object, and the one test that reads the field is `capture_ready_test.go:277`. Nothing therefore expects the `ev-` form today. INFERENCE: the entity resolver E3, not built (`docs/current-architecture.md`, E2 row), would be the first reader and must take the object id. F24 pins the object id on the new host and the old.

**Rollback:** revert the host; the routes disappear, **the rows written stay and are not inert**: the ready list keeps naming graph event object ids on the new host and the old one alike. Removing rows is a purge or a destructive production act: not in this design (black, the owner).

### Step 1c (the count; orange)
**Adds:** `internal/platform/graph_count.go` (the count of section 5 through `ReadAttribution`, chunked, set exclusion), replacing 1b's fixed answer in the stats `count` and in the per-event `corroboration` field. **Tests:** F7, F9, F10, F64, F73, F81 (the fixed answer is gone). **Proves alone:** the count over fixtures with every `ReadAttribution` result (`resolved`, `unknown`, `not_attributed`, own, error); it is the number the "two origins" clause reads, **proved with step 2** (the clause is `corroboration` >= 2). **Dependency:** 1b and G2a commit 2. **Class:** orange (a read and a number nothing decides on). **Guest-security trailers:** not triggered if the handler file is not edited (if `objectgraph_handlers.go` is touched, triggered). **Rollback:** revert; the read returns 1b's fixed answer; nothing else reads it.
F10, F64, F73, F81 (the fixed answer is gone). **Proves alone:** the count over fixtures with every `ReadAttribution` result (`resolved`, `unknown`, `not_attributed`, own, error); it is the number the "two origins" clause reads, **proved with step 2** (the clause is two counted keys). **Dependency:** 1b and G2a commit 2. **Class:** orange (a read and a number nothing decides on). **Guest-security trailers:** not triggered if the handler file is not edited (the stats answer is in a new file; if `objectgraph_handlers.go` is touched, triggered). **Rollback:** revert; the stats read returns 1b's fixed answer; nothing else reads it.

### Step 2 (guest; red)
**Adds:** section 6 in `internal/agentcore` (`event_layer.go` and a new export file), the sends in `internal/researchtools/capture_neighbours.go`, the neutral `eventID` use, and the relayed-guest entries: the two paths in `internal/siterelay/routes.go` (the 8086 list) and their rows in `routes_parity_test.go` `guestCalls` (section 8).

**Tests:** F2b, F3, F13, F14, F16 (guest half), F18, F19 (guest half), F20, F26, F29, F35 (guest half), F36, F40 (guest half), F57, F59 (guest half), F60, F63, F67 (guest half), F69, F75 to F78, F80, F83 to F86, and the siterelay parity test. (F59, F67 and F78 are guest tests in this step.)

**Proves alone:** the **sequential** drill clause of the acceptance ("one event, two origins, same id offered", with 1c's count), and that a new guest on an old corpusd flushes as today with its items pending (F76). **Dependency:** 1b (and 1c for the count in the drill; the identity clauses do not need 1c); a decision of 4.2's index before it starts. **Class:** red (a candidate in an existing model call; guest-to-corpusd writes). **Guest-security trailers: triggered** (`internal/agentcore/`, `internal/siterelay/`).

**Rollback:** revert the guest and nothing writes. A host-only revert while step-2 guests live makes them log "old corpusd", keep their items pending and flush as today; **claims, edges, events and mirrors already written stay** (a computer that joined a foreign event keeps a mirror it no longer exports, and the ready list still shows the edges, as under 1b). A lost guest disk loses unexported memberships (R1); a crash restart never resumes a queue item.

**The drill** (`scripts/proofs/graph-event-identity-deployed.sh`, the lead, drill account only; no host name or token).
1. Staging serves the pushed commit; two drill computers D1 and D2 under one owner, both on the build under test.
2. Sequential, 10 occurrences: seed outlet X's item to D1 and outlet Y's to D2 through the poll path; wait for embeddings; flush D1, wait for its export, flush D2. The read route's per-event answer shows `members` >= 2 and **`corroboration` >= 2** (4.3) with claims from both computers.
3. D2's `GET /api/autopaper/events` lists it (mirror); **a third outlet's report of the same occurrence** (not a new occurrence) reaches D1 and then D2: each flush is offered the same id (`mapped_graph`, events API).
4. `calls=` of each flush equals the controlled baseline on the previous build in the same run (F26).
5. Skew: D1 on the previous build; D2 exports; D1 flushes as today. Live readings before step 2 (read only): neighbours bytes and latency at 5,000 ids, and the owner pool's plan against `vectorExactMaxRows`. **Bar (Q5):** one event with two counted keys in at least 9 of 10 sequential occurrences; calls equal the baseline. No concurrent bar.

## 11. Residuals and owner questions (default each)
**Residuals.** R1 unexported memberships are lost with a guest disk; an occurrence whose creating computer never exported (a fork, a restore) has no graph event. R2 memberships past the index caps (20,000) are never exported, and a corpus restore older than the newest 1,000 and the backlog is repaired only up to the caps by a guest restart. R3 a wrong join has no undo. R4 concurrent mints stay two events, and their frequency is not measured here. R5 the graph count overcounts wire copies and differs from the local count. R6 a paper on a second domain is not excluded as its own outlet.
R7 a conflict is logged and counted, not repaired. R8 a capture whose queue item died in a crash is never evented (pre-existing). R9 a capture made ineligible between the check and the edge stays a member. R10 a graph candidate carries a headline only, so its join judgement is weaker. R11 an export racing a purge can resurrect an edge if a computer was restarted during the grace (the delete flow stops them at the request, section 8).
- Q1 **Custody.** Default in force; nothing guest-computed counts; no score on a count before G3's audit.
- Q2 **Sequential delivery**, the merge producer as G1's next design, N7 held at rehearsal until it lands. Default: yes.
- Q3 No platform-tier-only rule on the export, as for story events. Default: no; owner binding plus the mechanical checks of 4.1.
- Q4 A purge removes the owner's events, claims and edges. Default: yes.
- Q5 The drill bar: 9 of 10 sequential occurrences, calls equal the baseline. Default: accept.
- Q6 **Purge gap.** `PurgeAccountData` does not itself stop or check the computers; the delete flow stops them at the request and destroys them after the data purge (section 8). Default: accept for this station (R11, F82).
Ledger claims: the wording of [step 1 lane CI green first push](../calibration/claims/20261209T0535Z-g1-step1-lane-ci-green-first-push.md) now means step 1b, the first red code step; [design review finds a blocking finding](../calibration/claims/20261209T0535Z-g1-design-review-finds-a-blocking-finding.md) (settled true); [sequential drill](../calibration/claims/20261209T0535Z-g1-sequential-drill-one-event-two-origins.md).

## 12. Failure list (tests first; each says the change that makes it fail)
Levels: U unit; P package on the Postgres-backed store; D deployed drill. Numbering is stable. **Removed (merge, deferred):** F4 to F6, F21, F25, F37, F41, F44, F46 to F55. Former dangling ids are folded: F27 into F16, F28 into F32, F43 into F26, F56 into F9, F66 into F65, F68 into F15.

| # | Test | Mutation | Lv | St |
|---|---|---|---|---|
| F1 | One `event_id` exported by its minter and then a non-minter: one graph event; the non-minter's event item is refused | a non-minter may write the event row | P | 1b |
| F2 | **Premise:** a write of one item by the lookup branch and one that loses the race on the insert branch (a graph wrapper whose `GetObject` misses an existing object, so it is deterministic): the id is in exactly one result's `Captured`, the other's `Repeats`; the wrapper really misses the lookup | a `Repeated` item is appended to `Captured` at `captures.go:237` | P | 1a |
| F2b | **Premise, guest:** a poll or read whose items are all `Repeated` queues nothing at `source_schedule.go:283`, `tool_profiles.go:390`, `read.go:187` | a site queues from `Repeats` | U | 2 |
| F3 | Sequential: A mints and exports; B (same owner) is offered A's event, joins: **B's local counted membership row exists with the graph `event_id`**, the mirror exists, B exports; one graph event, two keys; A's next flush is offered the same id **once** (an event A minted maps to A's own view) | owner scope omitted; mirror or membership omitted | P, D | 2 |
| F7 | Count by key: two members of different captures with one host key count once; `Follows` is never read | counting by member | P | 1c |
| F9 | Two members with different `claimed_origin` and one key count once; `claimed_origin` alone counts nothing; an address host differing from `claimed_origin` counts the address's key | the count reads the claim | P | 1c |
| F10 | The paper's key (default and a configured base URL) never counts; an empty paper key reads `unavailable`; `ReadAttribution` error reads `unavailable`, never 0 | an unnormalised compare; an error read as zero | P | 1c |
| F12 | Export twice, then a partial duplicate: object and edge row counts identical | the edge id includes metadata | P | 1b |
| F13 | 5xx: local memberships already written; distinct logged reason; one retry at the next flush, none inside it | a retry loop; failure read as nothing to export | P | 2 |
| F14 | Boot with unexported memberships and no flush: zero export requests; the first flush with a queue exports them by `read` | any export at boot | P | 2 |
| F15 | Old `created_at` rows survive every retention and sweep entry; purge of X removes X's events, claims and `in_event` edges, none of Y's; no route tombstones or deletes a claim, edge or event | a sweep names the kinds; purge omits claims or edges | P | 1b |
| F16 | New guest on old corpusd (404, no scope echo: runs as today); old guest on new corpusd gets byte-identical JSON (golden bytes); **an unknown `scope` is 400** | a field added to the old answer; silent fallback | P, U | 1b,2 |
| F17 | Another owner or computer than the binding is 403; an internal caller still meets 4.1's checks | owner taken from the body for a guest | P | 1b |
| F18 | Counting judge: equal `calls=` with and without graph candidates for 200 captures; the fixture holds a graph candidate that WOULD force a split (asserted: the with-graph plan alone has more calls); near budget (31.9k of 32k tokens) keeps the baseline | graph events added before the plan comparison | P | 2 |
| F19 | One neighbours request per 5,000 ids; DB statements and HTTP requests counted (about 60 edge statements per 5,000 ids), none per neighbour | a per-neighbour lookup | P | 1b,2 |
| F20 | A join to a foreign event is readable locally: mirror and the counted membership present, events API lists it, caps held | mirror omitted | P | 2 |
| F22 | Two owners with one URL never see or join each other's events; a capture first written by A is in B's owner-scope neighbours with A's index computer | owner predicate dropped | P | 1b |
| F24 | Step 1b changes no front, candidate-story or existing-request answer (byte identical on a fixture) **except the ready list: a neighbour with a complete membership now returns the graph event OBJECT id as `EventID` on the new and the old host, and no other ready-list field changes** | a story read reaches the new kinds; the ready list answers the guest `event_id` | P | 1b |
| F26 | Drill: one event, two origins, D2's events API and both next flushes show the same id; `calls=` equals a controlled baseline from the same run | the baseline is a drifting day | D | 2 |
| F29 | A mirror is never exported as a mint; 2,500 memberships send 2 requests of at most 1,000 in the first flush and the rest in the next | the guest sends one oversize request | P | 2 |
| F30 | A same-owner OTHER-computer capture (object's `computer_id`) is `refused:not_callers_capture`, nothing written | the check is owner-only | P | 1b |
| F31 | A minted `event_id` not equal to `eventID(caller, opened_by)`, or `opened_by` not the caller's, is `refused:bad_event_id`; a golden id from the neutral package, called from both sides | the host trusts `event_id`; two copies of the formula | P | 1b |
| F32 | Private, tombstoned and superseded captures are `ineligible` and never offered by neighbours nor exported; Go predicate and SQL predicate agree over one fixture | a check missing | P | 1b |
| F33 | A foreign-event membership of the caller's own capture is written; to an absent event `unknown_event`, nothing written | foreign joins refused; a claim inserted before the event check | P | 1b |
| F34 | 8 concurrent exporters put one capture in two events: one claim, one edge, the rest `conflict`; the same request 3 times: `existing`, counts unchanged | check-then-act | P | 1b |
| F35 | One good, one `unknown_event`, one `ineligible`, one `conflict`, one `pending` item: the good written, the rest typed, HTTP 200; guest: a refused item is sent once over 3 flushes | an item aborts the batch; unbounded resend | P | 1b,2 |
| F36 | A first flush reads at most 4 times (20,000 ids) for 25,000 local memberships and counts `export_past_cap` = 5,000; a later flush reads once (1,000 ids); a flush with no queue sends nothing | a full re-export per flush; a timer | P | 2 |
| F38 | An old registry fixture (the tables of `f73c5ed0c`) lists, reads and walks edges with the new kinds present; the registry coverage and writer-gate tests pass with the kinds named by the writer and not Reserved | a reader switches on kind; the kinds registered Reserved | P | 1b |
| F39 | One event round-trips export, neighbours, mirror: keys are `ev-<20 hex>`; edge ends are object ids | an object id as a key | U, P | 1b |
| F40 | Truncated answer: the question for an `incomplete_ids` capture has NO graph candidate, a neighbour with no `graph_events` entry is never offered, `graph_incomplete` counted; other questions keep theirs | the list ignored | P | 1b,2 |
| F42 | Owner pool over `vectorExactMaxRows` (set to 3 inside a test that restores it) answers `approximate` and still answers | the pool ignores the cap | P | 1b |
| F45 | **Premise (not a mutation of this design):** a changed doc hash gives two captures, two events, no hash join | a hash merges them | P | 1b |
| F57 | Any 404 keeps items pending (Go-mux plain body logged once per process, JSON `apiError` logged every time) | a 404 drops items | U | 2 |
| F58 | A capture whose object is readable but whose `proj_capture_index` row is absent: written; index row says another computer but the object says the caller's: written; object absent: `pending`, written once it exists | ownership read from the projection | P | 1b |
| F59 | A store fault after the claim, before the edge: `pending`; drop all guest state; the next `read` says `incomplete` or completes it, `complete` | `complete` read from the claim only; answering before the edge | P | 1b,2 |
| F60 | 20,000 unexported memberships: no flush sends more than 2,000 memberships with their closure; all complete after 10 flushes with a queue; a snapshot-restored host is NOT repaired beyond the window by later flushes of one process (**a pin of a known limit, not a guarantee**) and IS repaired by the next process's first flush up to the caps | no per-flush cap; a boot export | P | 2 |
| F61 | A membership to another owner's event id (same string) is `unknown_event`, nothing written, no claim row | the event looked up without the owner | P | 1b |
| F62 | 66,000 ids through `GetObjects` and the edge lookup succeed; a 6,000-id answer past the byte cap lists the rest in `incomplete_ids` | the unchunked `IN` list | P | 1b |
| F63 | A chunk where graph candidates force one more call or a summary fallback: the flush drops them, calls equal today's, `graph_dropped_budget` counted | candidates kept without the comparison | P | 2 |
| F64 | A member with a `resolved` result counts that key; `unknown` counts nothing though the address has a key; `not_attributed` counts `PublisherKey(address)`; three copies of one wire story count 3 (pinned); `t.me/<channel>` has no key; one statement per 1,000 members | computed key beats the stored one; one statement per member | P | 1c |
| F65 | The stored headline is the opener's title clipped to 300 runes and a guest headline is ignored; every claim has `basis: guest_asserted`, the `decision_id`, `computer_id`, `claimed_origin` (<=100 runes) | a field dropped on write | P | 1b |
| F67 | Events before memberships in one batch; `unknown_event` leaves no claim row; an item missing from the answer reads pending on the guest | the claim inserted before the event check | P | 1b,2 |
| F69 | **Closure:** 2,500 memberships over 1,200 minted events: every request's memberships have their minted events in the same or an earlier request; no `unknown_event` for an own event; `export_closure_bug` stays 0; a foreign-event membership needs no event item | memberships and events batched separately | P | 2 |
| F70 | A membership with `p` 0.91 or 1.2 is `refused:bad_p`; no claim, no edge, no count | `p` unchecked | P | 1b |
| F71 | **Read route owner scope:** owner Y's capture ids, another computer's ids, and Y's event ids asked by X answer `absent` / `unknown` exactly as missing ones do; `stats` counts only the body's owner and a bound guest cannot name another | ids looked up without the owner | P | 1b |
| F72 | **Orphan claim:** a claim with no edge for a capture outside the newest 1,000 and the index caps, then a process restart: a read or export completes the edge; a different-event request is still `conflict`; a claim whose event is gone is counted `claim_without_local_membership` | repair only in re-read windows | P | 1b |
| F73 | **Count set exclusion:** two non-paper keys count 2; no paper member leaves the count unchanged; a paper member is excluded; two keys plus the paper's count 2 | "minus the paper's key" | P | 1c |
| F74 | **Purge crash:** an event with more than 50 members; crash after each of the four steps and rerun: no claim, event or `in_event` edge of X remains, none of Y's changes; the claim list pages past 50 | claims deleted before edges (an orphan edge survives a crash); a claim list at the default limit of 50 | P | 1b |
| F75 | A join writes the mirror, registers the view and writes the counted local membership (`Tentative:false`, graph `event_id`, `p`); the export carries it | the membership omitted on a graph join | P | 2 |
| F76 | Old corpusd for 3 flushes: items stay pending and are NOT counted terminal; after the host upgrades they export | a 404 read as terminal | P | 2 |
| F77 | A neighbour of another computer in an event THIS computer minted resolves to the local view: one alias offered | a second alias for one event | P | 2 |
| F78 | `pending` for an absent capture is resent at most 3 flushes, then `export_gave_up`; the next process asks again | an unbounded resend | P | 2 |
| F79 | `ListEdgesFromAny` with 1,001 results for 1,000 ids reaches the explicit limit and the route errors; limit 0 is never passed | the default limit of 50 | P | 1b |
| F80 | **R6 per chunk:** a plan that is equal in calls but one chunk re-prepares with a split or fallback: that chunk drops graph candidates, others keep theirs | the comparison once per flush only | P | 2 |
| F81 | 1b: the stats `count` and each event's `corroboration` answer the fixed unavailable string and nothing else for the count; 1c: both answer a number | the fixed answer a switch; or a number before 1c | P | 1b,1c |
| F82 | **Pin:** an export racing purge on a fixture re-creates an edge (`PutEdge` resets the tombstone); the purge test names the precondition (computers not restarted during the grace) | the pin hides the race | P | 1b |
| F83 | **`unknown_event`, waiting:** an own minted event's item answers `pending` (clock skew) and its membership answers `unknown_event`: the membership is not counted as an error, `export_closure_bug` stays 0, both are re-sent next flush and given up together after 3 (`export_gave_up`) | the membership counted as `export_closure_bug`, or dropped at once | P | 2 |
| F84 | **`unknown_event`, closure bug:** an own event the host answered `written` whose membership answers `unknown_event`: `export_closure_bug` is 1, logged with both ids, not retried | read as a retry or as waiting | P | 2 |
| F85 | **`unknown_event`, foreign:** a membership to another computer's event the host no longer has (purged between the read and the export): retried at most 3 flushes, then terminal for the process, `export_foreign_event_gone` counted, the local membership and mirror still present, `export_closure_bug` stays 0 | unbounded retry; the local membership deleted; counted as a closure bug | P | 2 |
| F86 | **Tentative graph join:** a tentative decision toward a graph candidate writes no membership and no mirror and exports nothing; a tentative decision toward a local view still writes its local tentative row as today | `writeMembership(tentative=true)` reached for a graph view | P | 2 |

## 13. Round 1, 2 and 3 findings: answered here, or deferred to the merge design
| Finding | Where |
|---|---|
| D1 merge producer; s2-B1 chains; s2-B4 cross-computer merge; s2-B6 step 3 old host; s2-B8 `choir.event_alias`; r2 s1-1, s1-2 | **deferred**, section 9 |
| D2 custody; s2-B5, s1-13, s1-8 publisher key | 3, 5, 7, F9, F10, F64 |
| D3 guest-asserted basis; E1 export authority; s1-3 object not projection; E2 atomic membership; E3 no poison item; E4 restart; E5 to E8; E9, E10; s2-B9; s1-4; s1-9; r2 non-blocking | 3, 4.1, 6, 8, 10, F30 to F35, F57 to F67 |
| **r3 s1-1** caps strand the backlog | 6 closure batching, 4.1 caps, F60, F69 |
| **r3 s1-2** G2a order; count not needed for identity | 7, 10 (1b, 1c), 5, F81 |
| r3 s1-3 rollback not inert; ready list | 10 (1b), 1 table, F24 |
| r3 s1-4 route placement | 4, 1 table |
| r3 s1-5 `ListEdgesFromAny` limit | 4.2, F79 |
| r3 s1-6 foreign neighbour in own event | 6, F77, F3 |
| r3 s1-7 R6 per chunk | 6, F63, F80 |
| r3 s1-8 `pending` for absent capture capped | 6, 4.1, F78 |
| r3 s1-9 / s2-B1 stats and read owner scope | 4.3, F71 |
| r3 s1-10 registry Store and IdentityMode | 1 table, 3, 10 (1b) |
| r3 s1-11 / s2-B5 purge race and crash | 8, F74, F82 |
| r3 s1-12 headline only | 4.2, R10 |
| r3 s1-13 statement counts | 4.2, F19 |
| r3 s1-14 neutral eventID package | 2, F31 |
| r3 s2-B2 claim without edge | 3 host completion, F72 |
| r3 s2-B3 join writes the local membership | 1 table, 6, F3, F20, F75 |
| r3 s2-B4 count set exclusion | 5, F73 |
| r3 s2-B6 premise test scope | 0.3, 10 (1a, 2), F2, F2b |
| r3 s2 non-blocking: `p` check, dangling ids, "owner corpusd", neighbours request count, 25,000 sentence, old-host pending, index decision, `bad_time`, internal caller, step count, F18, F42, F45, F60 pin, 404 heuristic, forked computer, drill third item, first-flush recomputation, eligibility race | 4.1, 4.2, 6, 3, 10, 11, 12 |
| r3 s2 `unreconciled` not measurable; false-join repair | 9, R3, R4 |
| s1-7, s1-11, s1-12 of round 2 | not named by the instruction; text not given: UNVERIFIED |
| **r4 s2 blocking 1**, **r4 s1-1** `unknown_event` had two rules (ruling B) | 6 (one rule, three cases), 4.1, F69, F83 to F85 |
| r4 s1-2 tentative graph join (ruling C) | 6, F75, F86 |
| r4 s1-3 paged query for edges and claims; F74 over 50 members (ruling D) | 8, 10 (1b), F74 |
| r4 s1-4 F2 deterministic (the graph wrapper) | 0.3, 10 (1a), F2 |
| r4 s1-5 class of 1a; r4 s1-6 dependency line (ruling A, G: 1a yellow, registers nothing, 1b registers) | 0, 1 table, 3, 10, F38 |
| r4 s1-7 route reach (ruling F) | 8 (how the guest reaches the corpus service), 10 (step 2) |
| r4 s2 a to-side purge derivation dead weight | 8, F74 |
| r4 s2 b step lists wrong | 10 (1b, 2), F78 |
| r4 s2 c repair and the re-read window | 3 (what completion reaches), F72 |
| r4 s2 d "two counted keys" surface | 4.3 (`corroboration`), 5, 10 (drill), F81 |
| r4 s2 e ready list `EventID` consumers | 10 (1b), F24 |
| r4 s2 f purge race and computers | 8, R11, Q6, F82 |
| r4 s2 g header lists every mechanism | the header |
