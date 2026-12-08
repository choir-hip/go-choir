# Hosts as peers: one writer, a second copy, and a number (2026-12-08)

Standing: undecided | kind: wanted | settled-by: the owner's verdict on the decisions section and the deployed proofs of the route's first five steps

Revision 3, after two rounds of design review and the owner's rulings in [the direction](owner-direction-three-hosts-and-a-minimal-home-2026-12-08.md). The bucket's server key can delete objects but not old versions; versions are kept 30 days.


Read-only, at origin/main. **[V]** = I read it at the place cited. **[B]** = belief. Estimates are in agent time: each step is hours of building once the design is accepted.

## The recommendation

**One mechanism, used everywhere: a log of records, copied down a chain of servers, with a number that only rises.**

- A **unit** is one thing's durable state: a computer, sign-in and mail, or a corpus. Its truth is an append-only **log** of records, each naming the digest (fingerprint) of the one before. SQLite files are **projections**: tables built by applying the log. They are never copied between servers.
- One server is the unit's **writer**. The others are **followers** in a fixed order. A write is **acknowledged** (promised to the caller) only when the last follower has it on disk.
- The **epoch** is a signed record saying who the writer is. To fail over, a person **promotes** a follower: a new epoch record is issued and every server refuses the old writer from then on.

No clock decides safety. No vote, no consensus system, no leader, no copying of live database files.

Servers are configured alike (owner ruling). Each runs every service. What differs is data: which units a server writes.

**Order of work:** the paper gets a snapshot now (being built). Then the smallest slice of the mechanism is built and tested with no VM (section 7). Then ordinary computers are copied. The paper is replicated only after its store is cut down.

## 1. The mechanism

**Topology.** Two servers: writer → one follower. Three: a chain, writer → f1 → f2; f1 forwards before answering, and the acknowledgement comes from the end. Each copy is a prefix of the one before it, so "which copy is promoted" has one answer. Two followers acknowledging separately would need a vote; rejected.

**Promotion by containment, never length.** Copies exchange (sequence, chain digest). A copy may be promoted only if every other reachable copy's log is a prefix of it. If neither contains the other, refuse and call a person.

**The epoch record.** `{unit, epoch, writer, the sequence and digest it starts from}`, signed. Every server, the front door and the gateway verify it and refuse writes, model calls and publishes under an older one, as the gateway does for a stale epoch today [V] `internal/placement/fence.go:9-15`.

**Who signs it.** The reviewer proposed the offline root key. That puts the root device in a person's hand at every failure. **Position: three keys.**

| Key | Held by | Signs |
| --- | --- | --- |
| root | the owner, offline | certificates for servers and for the promotion key; nothing else |
| promotion key | the identity unit's writer, and the owner | epoch records |
| tape key (`platform-control`) | every server | head receipts |

A computer's promotion is a record written into the identity unit's own log, so promotions are ordered by one log and a cut-off server cannot issue one (its write is never acknowledged). If the lost server was the identity writer, the owner first promotes the identity unit with their own copy of the key, then the rest. One person, two commands, no root device. A stolen promotion key is revoked by the root.

**A cut-off writer.** Three rules:
1. Everything it shows is stamped "epoch N, last acknowledged sequence S".
2. The disk image is fenced: promotion starts a new image generation; the old server's VM is stopped, and its uploads under the old generation are refused.
3. **Effects wait for the acknowledgement.** Effects leave a computer through three doors today: the gateway (model calls, search, fetch, spend) [V] `internal/siterelay/routes.go:71-78`, the publish route [V] same file `:61-63`, and mail. The computer first appends an intent record carrying an idempotency key; only when that is acknowledged does the door act, and it checks the epoch. A replay re-drives with the same key, so nothing is sent twice. Cost: one append round trip per effect, milliseconds [B, round trip unmeasured], against model calls that take seconds.

**Two servers, follower down.** Appends continue and are acknowledged as **unprotected** (this disk only). The computer and the operator page show it. Mail sends, publishes and spending grants are refused unless the owner overrides with a recorded act; model calls continue. **Re-attachment:** a returning follower with the same epoch and a log that is a prefix of the writer's is sent the missing range; both check the chain digest before it acknowledges. If it is not a prefix, it is wiped and reseeded. A returning server holding a *higher* epoch was promoted meanwhile: its line wins; the old writer's unprotected tail is discarded.

## 2. What is shipped: records, not database files

Revision 2 shipped SQLite's write-ahead log. **Dropped.** A follower that opens such a copy changes it, and the writer's checkpoints rewrite pages the follower never sees.

**A computer's unit** ships what it already fsyncs: tape records (event, payload, pin receipt [V] `internal/tapestore/format.go:33-37`), head receipts and chunks. The follower's `unit.db` is an index built from them. The computer's `state.db` is not on the follower; it is rebuilt from a snapshot plus the tail at promotion.

**The identity unit has no log today. It gets one.** In plain words: every change to sign-in or mail becomes "write a record, wait for the acknowledgement, then apply it to SQLite". The record is the committed transaction: its statements and values, chained by digest, taken at one point where transactions commit, not at each call site. Each server applies the same records to its own `auth.db` and `mail.db`. **SQLite stays SQLite** for every read and for the file format; what changes is that the file is no longer the truth, the log is. Mail bodies travel as chunks. A test refuses statements whose result depends on the clock or chance.

The alternative is LiteFS, which copies SQLite synchronously. It needs a special file mount and its own primary election in the sign-in path. Rejected: a second mechanism where one will do.

## 3. Keys and receipts

**Read now, not deferred:** the guest accepts exactly one tape key id; any other is refused [V] `internal/selfdev/credentials.go:836-847`. The host side already resolves several keys, each valid for a range of sequences [V] `internal/platform/control_keys.go:33-71`. So per-server tape keys would break every running guest. **Position: all servers share the one tape key** (owner ruling: it may live on every host; servers alike). No guest change at the append move. The guest learns a key set only before a personal machine may write.

**Revocation.** A receipt is valid if its key was valid at its sequence and no revocation with an earlier point exists. The key list carries a version; a receipt names the lowest list version it may be checked against, so an old list cannot revive a key. Receipts between a suspected compromise and the revocation are marked **suspect**; checkpoints, owner acts and publications in that window need a second signature. Keys retired before the oldest hot receipt go cold with their segments.

The append transaction, its checks and the compact receipt are as in revision 2, from the real code [V] `internal/platform/computer_events.go:222-345`.

## 4. Snapshot plus tail

- The snapshot's head sequence is read as the first statement **inside** the read transaction [V] `internal/snapshot/snapshot.go:8-10, 424-426`. No gap or duplicate on restore.
- Closed partition files are each read in their own short transaction [V] same file `:22-23`. Only the live core needs the long one.
- **Constraint on the streaming writer:** it keeps today's chunk and root format, so reverting it loses nothing.
- **The paper can have a snapshot now.** The log that grows while the read is held is megabytes. Home has 175 GiB free for about 55 GiB of new chunks.
- The guarantee: newest verified snapshot within 270,000 events and 7 days of the head; alarm at that; *not durable* past 540,000.
- Loss: no acknowledged event. Rebuild: 15 to 40 minutes at the bound; zero tail on a planned move.

## 5. The paper and the corpus

**Cut A first:** the paper's store is "mostly the machinery's own log" [V] `docs/changes.md:615`. Closed run memory, event bodies, commands and settled records move to daily partition files, which exist today for tool results only [V] `internal/store/telemetry_partition.go:3-11`. The paper is replicated after this, not before.

**The corpus is units too.** One capture unit per scope (the public corpus; each organisation's): writer, followers, epoch. A capture is a record; its body is a chunk; rows, text index and vectors are projections each server builds. No database with standbys. Copies follow the chain, so every server holds every public body: 53.2 GiB each.

**Private scopes.** Each scope has its own pool, its own file naming key and its own **encryption key, kept in the identity unit**. A grant to read is a grant of the key; revoking is rotating it. The price: the same document held by two scopes is stored twice. The public pool is unaffected; the cost is each private scope's own bytes [B, not sized].

**Published records.**
- A retraction names the hash of the version it retracts and is applied even if it arrives first.
- A server does not announce a story's newest version until it holds the whole chain.
- Scores are computed by a scorer with a version number; only a human action is a new signed record.

Versions are already immutable, chained and signed [V] `internal/platform/publication_versions.go:13-17, 61-67`.

## 6. A person's own machine

Another realization of the same computer (owner ruling). It is the writer; servers follow. Offline, the default is **pause, which freezes the VM**, not only the tape. It holds its computer's key and a tape key certified for that computer only. Credits are for hours served as writer, proved by the followers' acknowledgements.

## 7. The smallest slice, built first

**Package `internal/unitlog`; binary `cmd/unitlog-drill`.** No VM, no database, no guest. Two processes on one machine through a proxy that can cut the link; then the same binaries on the two servers; a third process tests the chain.

**On disk, per unit:** tapestore segments (the existing record format and fsync rules), plus a `head` file `{epoch, seq, chain}` replaced by rename, plus `epoch.rec`, plus `chunks/<digest>`. `chain(n) = SHA-256(chain(n-1), seq, item digests)`.

**Wire:** length-prefixed frames on one TCP connection; a JSON header, then bodies.

| Message | Fields |
| --- | --- |
| `HELLO` | unit, epoch record, seq, chain |
| `HELLO_OK` | epoch, seq, chain |
| `CHUNK` | unit, digest, bytes |
| `APPEND` | unit, epoch, seq, prev chain, items `[{ns, digest, len}]`, chunk refs, bodies |
| `ACK` | unit, epoch, seq, chain, signature |
| `REFUSE` | code: `lower_epoch`, `bad_epoch_record`, `gap`, `prefix_mismatch`, `bad_digest`, `missing_chunk`, `unknown_unit`; with the follower's epoch record |
| `FETCH` | unit, from seq, to seq |
| `EPOCH` | an epoch record |

**The follower's checks, in order:** (1) the unit is known; (2) the epoch record's signature verifies; a lower epoch than held is refused; a higher one is stored; (3) `seq` is last + 1; an equal earlier seq with the same chain is acknowledged again; a different chain is `prefix_mismatch`; a later one is `gap`; (4) prev chain equals its own; (5) each body hashes to its digest; (6) every referenced chunk is held; (7) in a chain, forward and wait for the next `ACK`; (8) write, fsync the segment, replace `head`, fsync; (9) `ACK`.

**The writer:** `Append` returns `protected` only after the `ACK`. With no follower it returns `unprotected` only if the unit is in two-server mode, and `EffectAllowed()` is then false unless an override record exists.

**Promotion:** `promote <unit>` on a follower takes a signed epoch record for epoch + 1 starting at its own (seq, chain); it first asks every reachable copy for (seq, chain) and refuses unless each is a prefix of its own. It then sends `EPOCH` to all.

**Re-attachment:** on `HELLO`, the writer compares the follower's (seq, chain) with its own chain at that seq. Equal: it sends the range after it. Unequal: the follower is wiped and reseeded. If the other side shows a higher epoch, the writer stops and becomes the one reseeded.

**Tests, written first:**
1. Link cut mid-append: every `protected` append is on the follower; the cut one was not reported `protected`.
2. After promotion, the old writer's next append gets `lower_epoch`.
3. A follower sent seq + 2 answers `gap` and writes nothing.
4. Two logs of equal length that differ: promotion refused.
5. A longer log with a different prefix: promotion refused.
6. An append naming a chunk the follower lacks: `missing_chunk`.
7. Two-server mode, follower down: `unprotected`, shown; `EffectAllowed()` false; true after an override.
8. Re-attachment with a prefix: range replayed, chains equal.
9. Re-attachment after a promotion: old writer's tail discarded, reseeded.
10. Chain of three: the middle process is killed; nothing is `protected` without the end.
11. Follower killed between segment fsync and `head`: it restarts, repairs, and acknowledges the resend.
12. A forged epoch record: `bad_epoch_record`.

## 8. The route

| # | Step | Class | Deployed proof | Rollback |
| --- | --- | --- | --- | --- |
| 1 | Snapshot alarm, with publish, disk and copy alarms (being built) | yellow | fires for the paper | revert |
| 2 | Streaming snapshot (being built): drill computer, the owner's, then the paper | red | a new root for the paper | revert; format unchanged |
| 3 | The slice, section 7 | yellow | the twelve tests on the two servers | delete it |
| 4 | Ordinary computers: snapshot chunks, tail and receipts to the other server over the slice's protocol, after the fact, not yet gating appends; everything, the paper included, to S3 by restic | orange | chains equal on both; `restic check` | stop, delete copies |
| 5 | Rebuild the drill computer and the owner's on the other server; then a paper-sized store on the drill account | yellow | page digest matches, timed | delete the scratch computers |
| 6 | Cut A | red | the paper's core size; its snapshot time | partitions folded back by replay |
| 7 | The append path moves; effects gated; the paper replicated | red, two seats | tests 1, 2 and 7 against real computers | see below |
| 8 | Promote a follower (drill computer) | red | it serves from the other server | promote back |
| 9 | The identity unit's log | red | a cut-off writer cannot mint a session; projections equal on both | old write path, files in place |
| 10 | Capture units per scope; published records | red | a private body unreadable without its key; stories served from records alone | per part |
| 11 | Third server: chains of three, certificates by DNS challenge, deploys one server at a time | red | one server off, nothing acknowledged lost | remove it |
| 12 | A person's machine | red | a handoff there and back | hand back |

**Step 7's rollback, honestly.** Once a computer's appends are acknowledged by a follower, the old central row is behind. Going back means importing the follower's acknowledged log into the central database with a tool built and tested before the step, then re-enrolling. The shadow row covers only the hours before the first acknowledgement. Each computer crosses in ring order, drill first.

**The front door** sends writes only to a server that shows the current epoch record and a reachable follower. **Retired:** `internal/stateship`, the state-move program, the planned home switch.

## 9. What the owner would notice

| Stage | A person using their computer | The paper's readers | One server lost |
| --- | --- | --- | --- |
| Today | nothing | nothing | if home: everything stops; the paper could not be rebuilt |
| After steps 1 to 5 | nothing | nothing | the paper and each computer can be rebuilt from S3 or the other server, by hand, in under an hour each; up to a day of the paper could be lost |
| After 6 to 8 | each action is a few milliseconds slower; a banner when their computer is "unprotected" | nothing | a person promotes; computers return in minutes; nothing acknowledged is lost. With only two servers the survivors run unprotected: mail and publishing wait for the owner's override |
| After 9 and 10 | sign-in continues after a promotion; no sign-in again except in one rare token case | stories load from any server; a retraction reaches every server | sign-in, mail and reading survive |
| After 11 | no banner in a single outage | nothing | nothing waits for an override; one command restores full protection |
| After 12 | may run their computer at home and earn credits; it freezes when offline | nothing | their machine lost: a server takes over from the last acknowledged record |

## 10. Rejected, and why

- **The offline root signs every promotion** (seat 2). A person would need the device at every failure. The promotion key does this; the root certifies it.
- **A tape key per server now** (revision 2, seat 2). The guest accepts one key id. Deferred to step 12.
- **Write-ahead-log shipping and LiteFS.** Section 2.
- **"The host has no room for the paper's snapshot"** (seat 2). 175 GiB free against 55. Adopted for replication: after Cut A.
- **Splitting the cold-store password by default** (seat 2). Offered, section 11.
- **Patroni or etcd; a personal machine as follower only; identity in PostgreSQL.** As in revision 2.

Every other point of the three reviews is adopted in the text above.

## 11. Decisions for the owner

| Decision | Default |
| --- | --- |
| The cold store's password and the escrow key are held by the owner and both servers, as today. Anyone who takes over a server can read every computer's history in S3. Keep, or split so that no single server can | keep until an organisation's scope exists; split then |
| While there are two servers and one is down: which acts need the owner's override | mail and spending wait; the paper's publishing gets a standing override, recorded once |
| A person's own web captures: public pool as today, or private until cited | private until cited |
| The promotion key on the identity writer and with the owner; the root offline | as stated |
| Edge: health-checked DNS or a floating address | health-checked DNS, one name |

## 12. Not determined

| Unknown | What settles it |
| --- | --- |
| Whether the bucket key can delete: a taken-over server could then destroy the cold store | read the key's policy; turn on versioning |
| Round trip between the servers | step 3 measures it |
| How many places commit a transaction in the sign-in and mail code | count before step 9 |
| The store's composition at 82 GiB; the published share of the graph | rerun the store reading; counts by kind |
| Whether cold tape events need corpus bodies to replay | read the replay of capture events |
| Share of model calls on the rotating token | one day of the gateway log |
| The size of what private scopes will store twice | first organisation |
