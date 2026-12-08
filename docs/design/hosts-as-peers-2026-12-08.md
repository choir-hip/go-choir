# Hosts as peers: one writer, a second copy, and a number (2026-12-08)

Standing: undecided | kind: wanted | settled-by: the owner's verdict on section 10 and the deployed proofs of steps 1 to 4 in section 8

Revision 2, after two design reviews and the owner's rulings in [the direction](owner-direction-three-hosts-and-a-minimal-home-2026-12-08.md). Not yet reviewed in this form.


**[V]** = I read it at the place cited. **[S1]** = the code-reading reviewer read it; I did not re-read. **[B]** = belief. Estimates are in agent time: each step is hours of building once the design is accepted.

## The recommendation

**One mechanism, used everywhere: a writer, a second copy, and a number.** Every piece of state that matters is a *unit* (a folder of SQLite and files) with one writer host, a *follower* (another server holding a live copy) and an *epoch* (a number that only rises). A write is acknowledged only when the follower has it. The follower refuses anything sent under a lower epoch. To fail over, a person promotes the follower, which raises the epoch. No clock, no vote, no consensus system, no leader.

Three kinds of thing use it:

1. **Each computer's unit**: a current snapshot plus the tape after it. The full tape is cold, in S3.
2. **One identity unit**: sign-in, mail and the rotating provider token. This is all that is left of home: 1 to 2 GiB.
3. **The corpus**: the captured world, in four parts, none of them a computer's state.

Published stories become signed records any server can serve.

**The paper first.** It has had no snapshot for eleven days and a lost disk would be refused today [V] `docs/problems/the-paper-has-had-no-snapshot-since-november-and-a-lost-disk-would-be-refused-2026-12-08.md`. Steps 1 and 2 fix that before any host work.

## 1. Today → after, for each noun

| Noun | Today | After |
| --- | --- | --- |
| Host | home does everything; a site runs VMs on home's orders | every server runs computers, the tape service, a gateway and the front door |
| Computer's working copy | disk image on its host; snapshot chunks, tape, heads and receipts on home | image, newest snapshots, tape tail, head and receipts in its unit on its host; a follower copy on another server |
| Full tape | 141.6 GiB hot on home | cold in S3 through restic; servers keep the tail only |
| Append | a serializable PostgreSQL transaction in corpusd on home [V] `internal/platform/computer_events.go:267-271` | a SQLite transaction in the unit, on the host that runs the computer (section 2) |
| Signer | one central key signs every head receipt [V] same file `:320` | a key per host, certified by a platform root (owner ruling) |
| Receipts | 29 GiB in PostgreSQL; the replay index [V] `internal/platform/receipt_compaction.go:3-7` | compact rows for the tail in the unit; older ones sealed and cold |
| Epoch | a row in home's database, read inside the append [V] `computer_events.go:276-289` | held in the unit and on the follower; the directory is a cache of hosts' claims |
| Owner acts | a log on home, consumed inside the append [V] `internal/platform/owner_acts.go:312-317` | a signed message delivered into the unit |
| Identity, mail, token | SQLite files on home | the identity unit: one writer, followers on the other servers |
| Published graph | rows in one database, one writer | signed immutable records; each server builds its own tables from them |
| Corpus | one pool of bodies by hash, readable by any guest [V] `internal/platform/captures.go:170-172`; rows and vectors in the graph database; no custodian [S1] | four parts, four custodians, one pool per scope (section 4) |
| The paper's store | one 82 GiB `state.db`, growing 2 GiB a day | a small live core plus closed daily files that go cold |
| Cold store | a nightly backup whose password lives on one host | S3 through restic, client-side encrypted; password and escrow key held in more than one place |
| Front door | one server | all three; one public name |

## 2. The append path, from the real one

**What the transaction does today** [V] `computer_events.go:222-345`: takes a per-computer lock and the tombstone gate; validates the pins; returns the old receipt on a retry; then in one serializable transaction reads the placement epoch, reads the head, runs the reducer, admits an owner act for `effect_accepted`, signs the head receipt, swaps the head, inserts the receipt, and joins a lifecycle receipt.

**After: the same steps as one SQLite transaction in the unit's `unit.db`,** run by the tape service on the computer's host. SQLite allows one writer per file, so it is serializable by construction.

| Check | Where its data lives after | How the host learns it |
| --- | --- | --- |
| epoch | `unit.db`, and the follower's copy | it changes only by promotion or a planned handoff, both written into the unit |
| tombstone (computer deleted) | `unit.db` | account deletion is an owner act (below) |
| owner act | an `owner_acts` table in `unit.db` | the identity unit, where the owner is signed in, signs the act with the owner-act key; the front door delivers it to the computer's host; the host verifies and stores it; the append marks it consumed in the same transaction |
| lifecycle receipt (start, stop, restart) | `unit.db` | the host's own vmctl writes it; it is already local to the host that runs the VM |
| idempotency and replay | compact receipt rows in `unit.db` | local |

**Who signs.** Each host has its own tape key. A platform root key signs a certificate for it: host, public key, first valid sequence, status. A unit carries the certificates of every host that ever signed for it, so its receipts verify anywhere, offline. Rotation is a new certificate; revocation is a root-signed record with a first invalid point. The per-computer key history table already has this shape [V] `computer_events.go:55-72`. The receipt's fields do not change; a guest verifies them with an exact count [V] same file `:315-319`.

**What a receipt becomes.** Two thirds of the 1.5 KB body respells the row's own columns, and a lossless compact form exists [V] `receipt_compaction.go:7-11`. The unit stores the compact form for the tail. When a segment is sealed its receipts are written beside it and go cold with it. A snapshot's head receipt vouches for the chain before it.

**The acknowledgement contract.**

1. The host fsyncs the event and commits the unit transaction.
2. It sends the event, its receipt row and **every chunk the event references** to the follower.
3. The follower refuses if the sender's epoch is below the one it holds. Otherwise it fsyncs and answers.
4. Only then is the append acknowledged to the computer.

Promotion raises the epoch on the follower's copy. From that instant the old host can never be acknowledged again, so anything it writes afterwards was never promised to anyone. Safety rests on what the follower holds, not on time. If the follower cannot be reached, appends wait while a new follower is seeded from snapshot plus tail. Appends are batched per fsync, so the cost is one round trip between servers per batch; the busiest computer makes about two a second [V] `docs/problems/tape-append-receipts-are-two-thirds-of-the-control-database-2026-12-06.md:24-26`.

## 3. The working copy: snapshot plus tail

**What exists** [V] `internal/snapshot/snapshot.go:8-31`: the guest reads every page of `state.db` in one read transaction into a scratch copy on its own disk, then cuts the copy into 4 MiB chunks, seals and uploads them. Sealing is deterministic, so unchanged page ranges are not uploaded again. The scratch copy is what broke the paper: a store over half its volume can never be copied.

**The snapshot that does not need a second copy.** A second record format already exists: a running digest over the pages in order, taken while streaming [V] `snapshot.go:77-80, 149-156`. Only its reader has landed [V] `docs/system-map.md` section 3. Finish the writer: stream pages from the read transaction straight to the sealer and uploader. The transaction stays open for the upload, about 4 minutes at 51 GiB against 7 for the copy [V] `docs/system-map.md` section 3.

**Truly incremental.** Closed daily partition files are never rewritten, so their chunks are identical in every snapshot [V] `internal/store/telemetry_partition.go:3-11`. Today only tool results are partitioned [V] same file, "Classes". Section 4 moves the rest of the closed history there.

**Cadence as a guarantee.** Rule per computer: newest verified snapshot within 270,000 events and 7 days of the head. The host holds both numbers and alarms at the rule; past 540,000 the computer is marked *not durable* on the operator page. "Verified" means a rebuild was run from it on the other server and the page digest matched. Restore finds the snapshot from the unit's root pointer, not by scanning the tape from zero [V] problem record, "What a lost disk costs".

**Where they go.** Snapshot chunks and the tail: to the follower under the contract above, and to S3 through restic on a loop. Segments older than the older kept snapshot are removed from the servers only after restic confirms them.

**Bound on loss.** Acknowledged events: none. File changes not yet referenced by an event: up to two minutes [V] `docs/computer-ontology.md:175-176`. **Bound on rebuild time:** the tail at 113 to 298 events a second; 270,000 events is 15 to 40 minutes. A planned move takes a snapshot at the stop, so its tail is zero.

## 4. The paper as a pattern

**What the 82 GiB holds.** Measured at 49.7 GiB on 2026-11-23: object bodies 15.7 GiB (events 3.6, Texture revisions 1.8, lifecycle commands 1.7, source references 1.6, records between desks 1.3, runs 1.2), run memory 7.3, headers 5.6, and about 20 GiB of index and page overhead for 8 million small objects. "The store is mostly the machinery's own log" [V] `docs/changes.md:615`. The captured world is already outside it: bodies in the host pool, rows and vectors in the graph database. So the store is not a corpus. It is an editor that never closes its books.

**Cut A, inside the computer: live core and closed history.** The core is current stories, open work, schedules and settings. Run memory, event bodies, commands and settled records move to daily partition files once closed. They are snapshotted once, then go cold with the tape. Nothing is lost: the store is a projection of the tape. Target [B]: a core under 10 GiB.

**Cut B, outside the computer: the corpus, four parts.**

| Part | What | Custodian | Copies |
| --- | --- | --- | --- |
| Bodies | immutable files by hash | the body store, a host service; registered as a system custodian, which the custody code allows [V] `internal/objectgraph/custody.go:47-50` | two servers and S3 |
| Rows | capture records, sources, labels | the capture service: one writer database with standbys | three |
| Index and vectors | derived from rows and bodies | the index builder; the text index is rebuilt per host, vectors travel with the rows | with the rows |
| Scope and grants | who may read which corpus | the identity unit | with it |

The paper's desks are clients of the capture service. The paper can move without the corpus, and the corpus can fail over without the paper. This is new: no custodian of captures exists today [S1]. It is a stated exception to "one CAS per computer for owner bytes" [V] `docs/choir-doctrine.md:477-478`: captures are world bytes.

**An organisation's paper** is the same: an editor, its own corpus, its own edition, on its own servers [V] `docs/roadmap-2026-10-31.md:90-95`. **Each scope has its own pool, and file names are keyed per scope**, so the same document has different names in two pools and nobody can test whether a private document exists. Reads flow down by grant. The only way up is the publish act.

**The published graph as signed records.** A published version is already an immutable payload, chained by the previous manifest's hash and signed [V] `internal/platform/publication_versions.go:13-17, 61-67`. Today it is stored as rows by one writer. After: the record is a file, signed by the publishing host's key, copied to every server; each server builds its own tables (front, entities, related, search) from the records. A retraction is a new record. Scores and verdicts become records or derived tables. One writer per story remains: its computer, fenced by its epoch.

## 5. The smallest single place

The identity unit: `auth.db`, mail, and the rotating provider token. SQLite stays SQLite; its write-ahead log is sent to the followers under the same contract. Minting or revoking a session, accepting a mail and refreshing the token are writes: no acknowledgement from a follower, no write. A cut-off old writer can still check existing sessions but cannot mint, accept or refresh. With three servers there are two followers and one acknowledgement is enough. **Promotion is a person's command on a follower**; it refuses unless it can see the other follower and takes the longer log. The token is refreshed only after an "about to refresh" record is acknowledged, so the follower always holds a usable token; a crash between the provider's answer and the commit is the one case that needs the owner to sign in again.

## 6. A person's own machine

Another realization of the same computer (owner ruling). It is the writer and a server is its follower, under the same contract. It holds its computer's key and nothing else: no other unit, no provider credential, no signing key but its own, certified for that one computer. Credits are paid for hours it served as writer, proved by the follower's acknowledgements, capped at the server cost avoided. Holding a backup earns none.

## 7. Bytes

| | Size | Copies | Total |
| --- | --- | --- | --- |
| ordinary units (29) | up to 2 GiB each [B] | 2 | 120 GiB |
| the paper, until Cut A | 82 GiB store plus its snapshot chunks | 2 | about 330 GiB [B] |
| corpus bodies | 53.2 | 2 | 106 |
| corpus rows, vectors, published tables | 21.7 | 3 | 65 |
| identity unit | 1 to 2 | 3 | 5 |
| cold, S3 | 141.6 tape now, plus backups | 1 | grows with the paper |

## 8. The route

| # | Step | Class | Deployed proof | Rollback |
| --- | --- | --- | --- | --- |
| 1 | Snapshot alarm; with it publish, disk and replication alarms and a prober outside the servers | yellow | it fires for the paper today | revert |
| 2 | Streaming snapshot (the page-digest writer). Drill computer, then the owner's, then the paper. Read the host's free disk first | red | a new root for the paper within 540,000 events; the alarm clears | revert; old snapshots still read |
| 3 | Per computer: snapshot chunks, roots, tail and its database rows to the second server and to S3 by restic; password and escrow key in two places | orange | digests match on both; `restic check`; lag shown | stop it, delete the copies |
| 4 | Rebuild the drill computer and the owner's on the other server from snapshot plus tail; then a copy of the paper's store on the drill account | yellow | page digest matches; timed | delete the scratch computers |
| 5 | The append path moves: tape service per host, `unit.db`, host keys under the root, the contract | red, two seats | a lower epoch refused by the follower; a host killed mid-append and nothing acknowledged is missing | head written back to the database row, kept in shadow one release |
| 6 | Promote a follower (drill computer) | red | it serves from the other server | start it on the old host |
| 7 | Cut A, then per-scope pools and the capture service, then publication records | red | the paper's core size; a private hash not findable in the public pool; a server serving stories from records alone | per cut |
| 8 | The identity unit | red | a cut-off writer cannot mint a session | file back in place |
| 9 | Third server: second followers, reseeding, certificates by DNS challenge, deploys one server at a time | red | one server off; nothing acknowledged lost | remove it |
| 10 | A person's machine | red | a handoff there and back | hand back |

Steps 1 to 4 need two servers and can start today. **Retired:** `internal/stateship`, the state-move program, the planned home switch. About 12 relay rows go at step 5; credentials, escrow, checkpoints and certificates stay until step 8 [S1].

## 9. The reviews' blocking points

| Point | Answer |
| --- | --- |
| Seat 1: section 2 rested on false claims about the append | **Adopted.** Section 2 is rebuilt from the real transaction |
| Seat 1: receipts are the replay index, not in the segment | **Adopted** |
| Seat 1: the folder lock is one machine only; a timed grant weakens the fence | **Adopted.** The follower is the fence |
| Seat 1: stateship cannot ship per computer | **Adopted.** Retired |
| Seat 1: the sha256 tree is part per computer, part shared | **Adopted.** Chunks and snapshots go with units; graph bodies and loose payloads with the records |
| Seat 1: no custodian of captures exists | **Adopted.** Stated as new |
| Seat 1: snapshot currency not guaranteed or alarmed | **Adopted.** Steps 1 and 2 |
| Seat 1: about 12 relay rows go, not 22 | **Adopted** |
| Seat 1: a live SQLite file must not be copied as a file | **Adopted.** Log frames under the contract |
| Seat 1: keep the personal machine a follower until the ontology says otherwise | **Rejected.** The owner ruled it another realization |
| Seat 2: safety on data, not time; no hand-rolled vote | **Adopted.** No lease, no vote, no observer |
| Seat 2: the leader is home renamed | **Adopted.** No leader; one identity unit |
| Seat 2: `auth.db` and mail split-brain | **Adopted.** Section 5 |
| Seat 2: the token needs a human | **Adopted in part.** One narrow crash case remains |
| Seat 2: identity as a journal in PostgreSQL | **Rejected.** SQLite stays SQLite; the contract gives the fence |
| Seat 2: the acknowledgement contract and the chunk ordering | **Adopted.** Section 2 |
| Seat 2: the corpus is four things; per-scope pools | **Adopted.** Section 4 |
| Seat 2: cold tier, key custody, byte budget | **Adopted.** S3 by restic; step 3; section 7 |
| Seat 2: first step is a snapshot drill, not a tape copy | **Adopted.** Steps 1 to 4 |
| Seat 2: credits are gameable | **Adopted.** Paid for writer hours only |
| Seat 2: edge, deploys, alarms missing | **Adopted in outline**, steps 1 and 9 |
| Seat 2: adopt Patroni or etcd for automatic promotion | **Rejected for now.** A person promotes |

## 10. Decisions for the owner

| Decision | Default |
| --- | --- |
| No second copy reachable and nowhere to seed one (the two-server weeks): wait, or run on one copy with that shown | run on one copy, shown, until the third server; then wait |
| A personal computer's own web captures: public pool as today, or private until cited in a publication | private until cited |
| Where the platform root key lives | with the owner, offline; used when a host is enrolled |
| Escrow key and restic password: how many places | all three servers and the owner |
| A person's machine offline: pause, or work on with those events marked local-only | pause |
| Edge: health-checked DNS or a floating address | health-checked DNS, one name |

The owner said "AWS CLI" for S3; the brief says restic. I took restic to S3, because it encrypts before upload.

## 11. Not determined

| Unknown | What settles it |
| --- | --- |
| Whether the host has room for the paper's new snapshot chunks | read free disk before step 2 |
| Whether a guest accepts receipts from several signer keys | read the guest verifier before step 5 |
| The store's composition at 82 GiB | rerun the store reading |
| The published share of the 21.7 GiB graph | counts by kind and owner |
| Whether cold tape events need corpus bodies to replay | read the replay of capture events |
| Round trip time between the servers | measure |
| Share of model calls that need the rotating token | one day of the gateway log |
| Whether streaming holds the read transaction acceptably at 82 GiB | step 2 on the drill copy |
