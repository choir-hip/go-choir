# Autopaper as its own system: parts, stores and the route to a million times (2026-12-08)

Standing: undecided | kind: wanted | settled-by: the owner's verdict on section 7

Draft, not reviewed to acceptance. Written under [the owner's direction of 2026-12-08](owner-direction-autopaper-scale-and-learning-2026-12-08.md). Two design reviews of the data architecture found that its first step (intake out of the VM) is wrong: a measurement the same day put polling at 5 to 10% of the paper's writes and desk turns at about 85%; the owner then ruled that the paper scales as several computers speaking precommitment records. Read the three drafts together; where they disagree the later owner words win.


Read-only, near origin/main. **[V]** = read at the place cited. **[B]** = belief or estimate. Replaces section 5 of `docs/design/hosts-as-peers-2026-12-08.md`. Effort is in agent-hours.

## The recommendation

**Autopaper is a public record with newsrooms attached. It is not a machine.**

It is three sets of immutable records and the workers that turn one into the next:

- **the corpus**: what the world said (captures);
- **the edition**: what a publisher concluded (signed story versions);
- **the audit log**: why (which captures, calls and verdicts led to each version).

A record is **immutable** (never edited), **content-addressed** (named by the hash of its bytes) and carries its **scope** (public, or one organisation's), its **day** and its **source or publisher**. Those keys are the whole scaling plan: anything keyed that way can be split across machines later without redesign.

Around the records are workers that hold nothing that cannot be rebuilt:

- **intake** fetches sources and writes captures;
- **newsrooms** read captures and write stories. The platform's newsroom is many small **beats** (one topic, region or language). A person's or an organisation's newsroom is the desks in their own computer. Both run the same desk runtime.

The million-fold growth is carried by the corpus, the edition and distribution, which are cheap per item. It is **not** carried by the platform running a million times more model calls. Other people's computers run the other newsrooms and pay for their own calls.

**First structural step: intake leaves the paper's VM** (section 6). It is the part least like a computer, the part that grows first, and the precondition for a second newsroom.

**One mechanism does five jobs.** The unit log of hosts-as-peers section 7 (an append-only log, a follower, a number that only rises) is also: a beat's working state, the cold copy in S3, a desktop's sync, and a publisher's feed that other papers follow. 
## 1. The parts

| Part | What it is | Today | Designed store | Custodian | Growth | Hot / cold | Read by |
| --- | --- | --- | --- | --- | --- | --- | --- |
| **Intake** | sources, schedules, the fetch | 253 chains of `source_poll_due` wakes inside the paper's VM, default 15 min [V] `internal/agentcore/source_schedule.go:26-42` | schedule rows in PostgreSQL; stateless workers; one work unit per (source, time slot) | intake service | with sources | all hot, tiny | newsrooms (arrival records) |
| **Corpus bodies** | fetched bytes, clean text, blocks | host disk by sha256 [V] `internal/platform/captures.go:25-29, 84`; three blobs per capture [V] `internal/sourcegraph/captures.go:214-215`; 53.2 GiB | S3 is the truth; servers cache recent days | corpus service (corpusd) | with captures | 7 to 30 days hot | newsrooms, citations |
| **Corpus records** | one row per capture | `og_objects` in PostgreSQL `graph`, body column included [V] `internal/platform/corpus_schema.go:96-112`; plus a 3 KB `source_ref` copy in the VM [V] investigation, section 6 | compact row (ids, hashes, scope, day, source) in PostgreSQL, partitioned by day; no copy in a newsroom | corpus service | with captures | recent partitions hot; old detached to S3 | search, newsrooms |
| **Index and vectors** | text search, nearest neighbours | term rows in PostgreSQL [V] `capture_index.go:86-93`; FTS5 file per computer [V] `capture_fulltext.go:3-6`; `halfvec(256)` with a `day` column [V] `vector_store.go:67-88` | derived segments keyed (scope, day); never the truth | corpus service | with captures | recent hot | search |
| **Newsroom** | the desks: judge, write, research | five desks in one VM; 12 shared slots [V] `internal/actor/dispatcher.go:145-148`; one model turn writes a cell | beats; section 3 | each desk, as today [V] `internal/objectgraph/custody.go:14-22` | with stories, not captures | n/a | n/a |
| **Working memory** | open stories, current revisions, recent run memory | all of it, for ever, in one 82 GiB `state.db` [V] investigation | one small SQLite per beat, rebuilt from snapshot plus tail | Texture for documents; each desk its kinds | flat: a 7-day window | all hot, small | that beat only |
| **Edition** | published versions and derived tables (front, entities, related) | versions immutable, hash-chained, signed by the platform [V] `internal/platform/publication_versions.go:6-17, 62-63` | signed records in S3 plus a head index in PostgreSQL; derived tables rebuildable | edition service (in corpusd) | with versions (about 960 a day [B] from `docs/system-map.md:277`) | front hot; permalinks cold | everyone |
| **Audit log** | the tape | 114.7 GiB, kept whole on a server [V] owner direction, "Measured" | per-beat log; sealed segments in S3; only the tail on a server | each beat's unit | with model calls | tail hot | provenance, learning, never a hot rebuild |
| **Scorecard** | forecasts, outcomes, lessons, trust | commitment records inside `state.db`, 9,500 a day [B] investigation | small permanent table in PostgreSQL | management | small | hot | every desk about itself (rule 2) |
| **Distribution** | web, Autoradio, other papers | routes on corpusd; front list filtered by an owner allowlist [V] `publication_front.go:176-216` | static signed records behind a cache; publisher feeds | edition service | with readers | cache | readers, phones, papers |

- **The audit log is for provenance and learning.** It answers "why does this story say this" and "was the forecast right". It is not how a hot store is rebuilt; a snapshot plus tail does that, per beat.
- **The scorecard leaves the log.** Retention must not delete the engine's fuel. Forecast and outcome pairs are small and are kept for good in their own table.

## 2. Scale

### Today, measured

| Quantity | Value |
| --- | --- |
| Sources | 253 [V] `docs/system-map.md:75` |
| Captures | about 10,400 a day (72,993 in a week; 65% are research's own web reads) [V] `system-map.md:80-81` |
| Model calls | about 28,000 a day: 2.8 per capture, 31 per publish [B] from `system-map.md:118-121, 252-253` |
| Bodies | about 0.8 GiB a day, about 80 KB a capture [B] |
| PostgreSQL graph | 21.7 GiB; about 25 KB a capture [B] |
| Newsroom's own log | 2.4 GiB a day of state plus 2.3 GB of tape [V] investigation |

**The newsroom's exhaust is six times the world it captured.** About 470 KB of log per 80 KB capture. That ratio, not the corpus, is what fills the disks.

### The bounds

Driver: captures a day. "As built" scales today's ratios. "Designed" applies this document.

| | Today | 10x | 1,000x | 1,000,000x |
| --- | ---: | ---: | ---: | ---: |
| Sources | 250 | 2,500 | 250,000 | 250 million, mostly people's and organisations' feeds |
| Captures a day | 10^4 | 10^5 | 10^7 | 10^10 |
| Stories touched a day | 470 | 5,000 | 10^5 [B] | 10^6 to 10^7: bounded by what happens, not by what is captured [B] |
| Bodies a day | 0.8 GiB | 8 GiB | 0.8 TiB | 800 TiB as built; 10 to 50 TiB designed |
| Records, as built (25 KB) | 0.3 GiB | 3 GiB | 250 GiB | no |
| Records, designed (1.5 KB) | | 0.15 GiB | 15 GiB | 15 TiB: many stores |
| Vectors (512 B each) | 5 MiB | 50 MiB | 5 GiB | 5 TiB |
| Newsroom log, as built | 4.7 GiB | 47 GiB | 4.7 TiB | no |
| Model calls a day, as built | 28,000 | 280,000 | 28 million | 28 billion |
| Model calls a day, designed | | 50,000 | 500,000 | platform 5 to 50 million; the rest is contributors' |

**Model calls are the real bound.** The paper's main model ran on a free session until 2026-12-04 [V] `system-map.md:259`, so today's true price is not known. At an assumed half a cent a call [B], as-built cost is 140 dollars a day now, 140,000 a day at 1,000x and absurd beyond. The owner's rule is the answer: fix the caller. Three fixes, in order of yield:

1. **Calls per story, not per capture.** A capture is first matched with no generative call: exact hash, then nearest vector. Only a capture that might move a story reaches a desk.
2. **One Jev call per batch.** Today the intake label and the event join are two calls a minute apart [V] `system-map.md:82-85`, and 63 of 121 flushes held one capture [V] `:279`. One call per beat per window, holding hundreds of captures and both questions.
3. **A desk turn reads a prepared context.** The management task opening already budgets 20,000 tokens [V] `management_tasks.go:72`; candidates are computed once, outside the turn.

### What breaks first

| Step | Breaks first | Evidence | The choice made now that turns it into "add machines" |
| --- | --- | --- | --- |
| **10x** | The one SQLite writer in the VM, and the 12 slots | write pool: 116,093 waits, 7.7 million ms in five hours; read pool full [V] investigation section 3; wake waits to 2m47s [V] `system-map.md:255` | beats: many small writers |
| **10x** | Whole-store witness and snapshot time | 55 of 66 minutes [V] `system-map.md:218` | a beat's file is megabytes |
| **1,000x** | One PostgreSQL server, by bytes not by rate | 10^7 inserts a day is 116 a second, easy; 250 GiB a day of fat rows is not | compact rows; day partitions; bodies and index out of the row |
| **1,000x** | One vector index | pgvector is comfortable to tens of millions per index [B] | segments by (scope, day); a query reads recent segments |
| **1,000x** | Bodies on every server's disk | 0.8 TiB a day | S3 as truth, servers cache |
| **1,000x** | One front page scored every 10 minutes | [V] `system-map.md:100-102` | an edition per beat and language |
| **1,000,000x** | Money for calls | above | contributors' newsrooms are their own computers |
| **1,000,000x** | Raw bytes | 0.3 EiB a year | keep clean text for all; raw bytes only where cited; compress; tier |
| **1,000,000x** | Any single writer of the graph | | one log per publisher; the graph is the union |
| **1,000,000x** | Abuse | | section 4 |

**PostgreSQL, honestly.** One server carries the designed records to past 1,000x: 15 GiB a day is 5 TiB a year, and partitions older than the hot window are detached and written to S3 as files. Rows are partitioned by day first, with scope and source as columns; the capture tables already carry owner and computer [V] `capture_index.go:62-84`. A second store is needed only when one day's hot partition outgrows one server, which the table puts between 1,000x and 100,000x. No distributed database is prescribed. What is prescribed is that PostgreSQL is a **projection**: the records in S3 and the logs are the truth, so the query store can be replaced or split by replaying them.

**Single writers that are acceptable, and until when:** one writer per beat (for ever: a story has one author, Texture [V] `system-map.md:91`); one writer per publisher feed (for ever); one corpus writer per scope (until about 1,000x, then one per scope and source shard, safe because capture records are idempotent by hash).

## 3. The newsroom

**Three units, each with one job.**

| Unit | What it is | Key | State |
| --- | --- | --- | --- |
| **Source batch** | one poll of one source | (source, time slot) | none; a retry writes the same hashes |
| **Story** | the unit of work and of authorship | story id | its document, records and last two runs |
| **Beat** | the unit of scheduling, isolation and memory | beat id | one unit log, one small SQLite |

A **beat** is a small newsroom: management, Texture and research for one topic, region or language. It has its own log, its own snapshot, its own writer. It is a **unit** in the sense of hosts-as-peers section 1, so it is copied, promoted and backed up by that mechanism with no special case.

**Routing.** Intake matches a capture to candidate stories by vector, with no generative call. A capture goes to the beat of the story it matches; else to its source's home beat. One arrival record per batch, as today [V] `system-map.md:86`. The arrival is a precommitment record: intake forecasts "this serves story S"; the beat's Feed or Decline settles it. Rule 1 holds, since the forecaster does not settle.

**Working state: a small SQLite per beat, not rows in PostgreSQL.** Reasons: the desk runtime already reads SQLite and commits a tray atomically; one writer per beat is natural; the file is disposable (snapshot plus tail); the witness is cheap; the owner's ruling keeps SQLite as SQLite. What a beat holds is what the investigation lists as needed live: open stories' records, current revisions, two runs per live document, 7 days of run memory. Everything else is in the corpus or the log. A beat that grows past a set size is split by story, which is a tape operation.

**What stays shared, in PostgreSQL:** the work queue of arrival records with leases, the corpus records, the edition's heads, the scorecard.

**The engine and custody survive unchanged inside a beat.** Across beats the two rules get easier: a beat's stories are settled by readers and by other beats' citations, which the author cannot write.

**What hosts a beat.** The same guest program. Two options (decision 2): a slim computer per beat (nothing new to build; about 4 GiB of memory each [V] `system-map.md:155-156`), or a worker process per beat on the host (cheaper per beat; a new host for the runtime). The paper is refused self-development by rule [V] `system-map.md:313`, so the VM's main purpose is unused by it.

**The paper as the test of the automatic computer.** General, and still tested by the paper: the desk runtime, cells, records, custody, the learning engine, the unit log, Texture documents, publication records. Paper-specific from now on: intake, the corpus, beat routing, the edition's derived tables, distribution. The test that keeps its value is a contributor's or an organisation's paper: that one **is** desks in an ordinary computer.

## 4. People as contributors

**The graph has no writer. Each publisher has one.**

- A **publisher** is a computer: the platform's beats, a person's computer, an organisation's paper. It has a key, certified by the identity unit against the account.
- A publisher's **feed** is an append-only log of signed records: publish (a version's manifest hash and what it cites), retract, and nothing else. One writer, by construction.
- The **Autopaper object graph is the union of the feeds.** Records are immutable and self-verifying, so merging them needs no coordinator. The platform's indexers follow feeds and build the derived tables.

Today the platform signs every manifest and the publisher signs nothing [V] `publication_versions.go:62-63`; takes are written by corpusd alone [V] `internal/platform/takes.go:6-8`. The change: the publisher signs, the platform countersigns admission.

**Citing the corpus.** A take cites a capture block by hash; the version carries its own copy of the cited text [V] `publication_versions.go:69-80`, so a citation survives the capture's retirement. A citation of a private capture holds the publish, as today [V] `system-map.md:96`.

**Bounds on strangers** (allowed by the contract; not limits on our own calls):

| Bound | Today | At scale |
| --- | --- | --- |
| Rate | 10 takes a day, 60 s, 512 KiB [V] `takes.go:47-51` | per publisher, by tier |
| Reach | an owner allowlist on the front [V] `publication_front.go:188-216` | reach is earned: a permalink is always granted; front, search rank and others' editions follow the publisher's reliability from outcomes its own account cannot write [V] `takes.go:12-15` |
| Removal | none found [B] | a signed moderation record naming a hash, applied even if it arrives first (hosts-as-peers section 5) |
| Cost | | a contributor's model calls are on their own credits |

The allowlist is a switch by the contract's own terms; earned reach replaces it.

**Private scopes.** Each scope has its own body pool and key (hosts-as-peers section 5). Today bodies are one pool by hash with no split by computer [V] owner direction, "Measured": a private body must not share it, or its hash confirms to an outsider that the document exists. Indexes are per scope; a query reads public plus the scopes its key opens; no index spans scopes. An organisation's paper is beats subscribed to the public arrival queue and to its own intake.

## 5. A person's own machine

Autopaper needs almost nothing. A contributor's computer is an ordinary computer, and its feed is written by whichever realization holds the epoch. The unit's requirements (snapshot plus tail synced, one writer, handoff, pause when offline) are hosts-as-peers sections 1 and 6.

Conflicts and additions:

1. **Hosts-as-peers section 5 says every server holds every public body.** Wrong beyond 10x. S3 is the truth; servers cache. The owner said there is no rush; nothing moves until step 6 below.
2. **Its "Cut A" (daily partition files inside the paper's store) is dropped.** Beats make the store small instead. Retention as tape operations stays.
3. **Its step 7 replicates "the paper".** There will be no such unit; beats are replicated as ordinary small units.
4. **A paused desktop cannot publish.** The publish door checks the epoch. This is correct and should be shown to the person.
5. **A phone driving the desktop's browser makes captures from a residential address.** Those are the person's own captures: private until cited (the default already proposed there).

## 6. The route

Each step is reversible and leaves the system better if the next never comes.

| # | Step | Hours | Class | Proof on staging | Rollback | Retires |
| --- | --- | ---: | --- | --- | --- | --- |
| a | Streaming snapshot for the paper (landing) | | red | a new root | revert | the refusal at 82 GiB |
| b | Alarms: snapshot age, publish silence, disk | | yellow | each fires once | revert | |
| c | Retention as tape operations: unread event kinds, an age cap on the carry rule | 8 to 12 | red | daily growth falls from 2.4 to about 1.5 GiB | a later op cannot restore rows; the tape keeps them | unbounded growth of two classes |
| **d** | **Intake leaves the VM** | 12 to 20 | red | below | revert; chains re-seed from the registry | the in-VM poll lane; `source_ref` copies for scheduled captures |
| e | The scorecard table; the call fixes of section 2 (one Jev call per window; match before judging) | 10 to 16 | orange | calls per capture, before and after | revert | the second intake call |
| f | A second beat: one slice of sources, its own unit | 10 to 20 | red | it publishes; the first beat's write waits fall | move the sources back | "the paper is one machine" |
| g | Bodies to S3 as truth; compact rows, day partitions | 15 to 25 | red | a body read after the local copy is removed | keep the local pool | the row's body column for captures |
| h | The first beat starts afresh from a checkpoint; the old file is archived | 6 to 10 | black | a 7-day store under 10 GiB [B] | the archive | the 82 GiB file |
| i | Publisher feeds; the publisher signs; earned reach | 20 to 30 | red | a second account's take reaches the front by outcomes | revert the reader | the allowlist |
| j | An organisation's scope | | red | a private body unreadable without its key | drop the scope | |

**Step d in full.** Schedules become rows in PostgreSQL. A host worker runs each poll as a unit keyed (source, slot), writes captures by the route used today, and delivers the arrival record to the paper's inbox. The paper's VM stops polling.

- *Why this one.* It is real traffic on the new shape (stateless, idempotent, keyed). It is what grows first. It puts the router outside any one newsroom, which step f needs. It is what an organisation's paper will subscribe to. And the captures are already on the host, so no data moves.
- *Why not the edition first.* Versions are already immutable signed records outside the VM. *Why not a beat first.* With intake inside the first newsroom there is no neutral place to route from.
- *Proof.* Over 24 hours: scheduled captures at least the prior week's daily mean; zero `source_poll_due` events on the paper's tape; publishes an hour unchanged; a poll replayed twice writes one capture.
- *Precommit* the four numbers in the ledger before landing.

## 7. Decisions for the owner

| # | Decision | Options | Conservative default |
| --- | --- | --- | --- |
| 1 | The first structural step | intake out (d); a second beat first; the edition first | intake out |
| 2 | What hosts a beat | a slim computer per beat; a worker process per beat | a slim computer now; revisit when beats pass about 20 |
| 3 | How beats are cut | by source group; by topic; by language or region | by source group first: it needs no judgment to route |
| 4 | When bodies move to S3 as truth | now; at step g; when a disk alarm fires | at step g |
| 5 | Raw bytes for ever, or clean text plus raw only where cited | keep all; keep cited | keep all until 100x, then decide with the bill in hand |
| 6 | Reach for contributors | earned by outcomes; allowlist kept; open to all | earned; the allowlist stays until step i |
| 7 | Step h: archive the 82 GiB file and start the first beat afresh | yes after f; keep it | yes, after a verified snapshot and after f |

## 8. Not determined

| Unknown | What settles it |
| --- | --- |
| The price of a model call now the free session has ended | one day of the gateway journal, by model |
| Bytes per capture, by blob (raw, text, blocks) | sizes by blob kind over one day of the pool |
| Bytes per capture in PostgreSQL, by table (terms, vectors, object rows) | `pg_total_relation_size` per table against row counts |
| Stories per capture as captures grow (the claim that stories are bounded by events) | the share of captures that Feed an existing story, by week |
| How a host service delivers an arrival record into a guest today | read the arrival Cast's minting path and the inbox route |
| Whether one account may own several computers that all reach the front | read vmctl ownership and the front filter together |
| Which event kinds hold the 8.8 GiB, and who reads settled records | the store composition reading, at a quiet hour |
| A beat's file size at 7 days; cross-beat duplicate stories | step f measures both |
