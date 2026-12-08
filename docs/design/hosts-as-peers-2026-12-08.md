# Hosts as peers: two servers, a witness and object storage (2026-12-08)

Standing: undecided | kind: wanted | settled-by: the owner's verdict on the decisions section and the deployed proofs of stations U1 and U2 of docs/definitions/choir-durable-hosts-2026-12-08.md

Revision 4. It answers the owner's words of 2026-12-08 in [the direction](owner-direction-three-hosts-and-a-minimal-home-2026-12-08.md): a small witness and S3 in place of a third server, and an established tool in place of a hand-built log. Revision 3 was never reviewed itself; the findings of the reviews of revisions 1 and 2 (in the scratch record of the session) are answered where they still apply, and listed in section 1. This revision has not been reviewed.

**[V]** means I read it at the place cited, at origin/main. **[M]** means it was measured on 2026-12-08 (conditions given). **[B]** means belief. **Unverified** means I did not find it. A name or a comment is not evidence that a thing is built ([current-architecture](../current-architecture.md)). Estimates are in agent time.

## The recommendation

- **Two servers run computers. They are configured alike.** Each can run every service. What differs is which data each one writes.
- **A small witness machine watches both servers.** It records what it saw when a promotion is asked for. It carries no traffic, runs no Choir service and holds no signing key. This is the lead's reading of the owner's "a micro aws box for routing"; the owner may correct it. It also receives a third copy of the small sign-in and mail data.
- **Object storage (S3) holds the cold copy of everything** through restic, and the replica of each SQLite file through Litestream.
- **SQLite files are copied by Litestream, not by anything we build.** The copy is asynchronous: a hard kill loses up to about a second of writes. The design says what that means for each kind of effect (section 5) and defaults to accepting it (decision D1).
- **Keep the epoch record from revision 3:** exactly one writer of a unit at an epoch; a signed record says who; the gateway, the publish route and mail refuse a stale epoch; **nothing promotes by itself**. A person promotes.
- **Capacity is added when people use it.** There is no third server until then (owner).

## 1. What changed from revision 3, and why

| Revision 3 | Revision 4 | Why |
| --- | --- | --- |
| A third server; chains of three | Two servers, a witness, S3 | the owner found no stock and proposed it; "This seems like a workable architecture" |
| A hand-built log of records, chained by digest, copied server to server (`internal/unitlog`, twelve tests, a wire protocol) | Litestream copies each SQLite file | owner: "this is kind of a solved problem". A mechanism we write is a mechanism we own forever |
| A write is acknowledged only when the last follower has it | A write is acknowledged when the local disk has it; the replica is about a second behind | no established tool gives a synchronous acknowledgement while the application keeps opening its own SQLite file (survey of 2026-12-07 and 08, `research-sqlite-replication.md`: Litestream is asynchronous, LiteFS's synchronous mode is only planned, rqlite and dqlite replace the file) |
| Effects wait for the acknowledgement | Effects do not wait; each kind is listed with what is repaired and what is accepted (section 5) | follows from the line above; owner decision D1 |
| "Unprotected" mode when the follower is down | The replica is S3, not the other server, so a survivor's writes to a replicated unit still have a copy | the replica no longer lives on the other server |
| Promotion by containment of logs | Promotion is a restore from the replica at a position, refused unless that position is the newest the witness and S3 show | Litestream has no log we own to compare |
| The epoch record lives in the identity unit's log | It is a small signed file in S3, on both servers and on the witness | there is no identity log |
| A twelve-step route | The stations of the mission file | the mission file owns the order |

**Reviews that still apply.** Round 1 (a code reader) found that the tape head is committed in one serializable PostgreSQL transaction on home, with the epoch check inside it [V] `internal/platform/computer_events.go`, and that the 29 GiB receipt table is the replay index. Revision 4 does not move the tape append (section 7), so those findings are respected, not answered. Round 2 asked for an epoch record that is signed and travels, a fence on the old writer's disk image, and idempotency keys on effects: sections 4 and 5. Round 2 also said Litestream "documents losing the last transaction": section 3 gives the measured size of that loss.

## 2. The parts

| Part | What it is | What it holds | What it must not do |
| --- | --- | --- | --- |
| Server A, server B | NixOS machines running computers and the Choir services; configured alike (owner: "Node A should have the same configuration as Node B") | the computers each writes; the tape key (section 8) | differ without a stated reason. The first difference was restic, absent on Node A |
| The witness | a small rented NixOS machine outside both servers; "maybe not the absolute smallest, but a little bit of room to grow" (owner) | a prober, an append-only log of what it saw, a receiver for the third copy of the small sign-in and mail files; read access to S3 | carry traffic; run any Choir service; hold a key that signs; promote |
| S3 | a private bucket, versioned; the servers' key can delete objects but not old versions, which are kept 30 days (mission file, "Approved by the owner and in place") | the restic repository (cold copy of computers: snapshot plus tail, and the nightly backup), the Litestream replicas, the current epoch record | be reached by a guest. Guests hold no keys |

Whether the witness is a router is unsettled: the owner said "for routing"; this design reads it as a watcher that routes nothing. If the owner wants it in the request path, it becomes a Choir service and station C1 changes.

**What the witness records.** When a person runs the promote command, the command asks the witness for its current observation: the last time each server answered, the lag it saw on each replicated unit, and a hash of its own log. The command puts that hash in the epoch record. The witness does not decide and does not sign. Its record is evidence for the person and for later review. It is not a vote: with two servers and a witness that holds no key, the person is the tie-break, as in revision 3.

## 3. Replication by Litestream

**Why Litestream.** It is established, in current release (0.5.19, 2026-12-02), needs no change to the application, works on the file from outside, uses no cgo, replicates to S3, and restores by position or time [`research-sqlite-replication.md`]. The alternatives and why not: LiteFS needs a FUSE mount and is nearly unmaintained; rqlite and dqlite replace the file (the first needs a cgo server, the second is C); libSQL and Turso change the engine; sqlite3_rsync is periodic only. None gives a synchronous acknowledgement over the application's own file.

**What was measured** (Litestream 0.5.19, 2026-12-08; our store settings: driver `modernc.org/sqlite`, WAL, `synchronous=FULL`, one writer connection, busy timeout 30 s; a synthetic writer at 300 transactions a second; a file replica; the database prefilled to 4.56 GiB) [M] `litestream-exp/REPORT.md`:

| Fact | The number, with its condition |
| --- | --- |
| Clean stop | the replica is identical to the source |
| Hard kill of the writer and Litestream | 0 to about 350 transactions lost, about 1.2 seconds at 300 a second, no gaps. The report does not say whether the kill was a process kill or a power cut; I read it as a process kill. **Unverified** |
| Our explicit checkpoints | each TRUNCATE or RESTART checkpoint never got past Litestream's read lock and stalled the writer for the full 30 second busy timeout. The store issues such checkpoints in four places [V]: `internal/store/open.go:533` (TRUNCATE), `internal/store/telemetry_partition.go:350` (TRUNCATE), `internal/store/header_body_split.go:456` (TRUNCATE), `internal/store/replay_durability.go:33` (FULL). So station E1 comes before any replication of a computer's store |
| The first snapshot | does not stream: it writes a full compressed copy locally (0.78 of the database on this data) then copies it; 3.7 GiB of local staging for 5 GiB of database; the write-ahead log grew to 594 MiB meanwhile. An 82 GiB store needs about 64 GiB of staging on its own volume. So the paper is **not** replicated this way until its store is small |
| Open upstream issue 1540 | a checkpoint outside Litestream can drop committed rows from the replica. It was not reproduced; the fixes are unmerged. The application must not checkpoint behind it, which is E1 again |
| Cost | about 29% of one core; memory 27 MiB median, 62 MiB peak; local staging 0.65 to 1.0 GiB steady; the replica about 3 times the database until retention. Writer latency p50 0.58 to 1.28 ms, p99 11.6 to 24.6 ms; the report gives no run without Litestream, so I cannot say what it added. **Unverified** |
| Restore | 9.1 GiB in 80 seconds from a local replica; a point-in-time restore lands up to about 30 seconds before the target, never after |
| Anomaly | `restore -o` with a relative path fails at the final rename: use absolute paths |

**What was not measured.** Real desk load; an S3 replica or an SFTP replica (so the upload time that sits on top of the 1.2 seconds is unknown); the largest ordinary computer; restore from S3; sign-in and mail files under their own settings (I did not read their pragmas; **unverified**); a store whose journal mode is changed by our own code (`internal/store/compact.go:467,746` and `internal/store/snapshot_to.go:263` set `journal_mode=DELETE` on a copy; whether any such path touches the live file is **unverified** and E1 reads it).

**Two further limits of the tool, from its documentation** [`research-sqlite-replication.md`, not re-read at source]:
- One replica destination per database in 0.5. The replica is therefore S3. The other server restores from S3; it is a warm start, not a live second file. The witness takes the third copy by restoring from S3 on a timer and checking the result (`PRAGMA integrity_check`), which costs seconds for the small sign-in and mail files. The alternative, the witness as the one destination with S3 fed from it, makes the witness a link in the write path and was rejected for that.
- It has no promotion or fencing. Section 4 supplies it.

**Where it runs.** For sign-in and mail the files are on a host, so Litestream runs on the host. For a computer's store the file is inside the guest (`state.db` in the computer's data image [V] `docs/system-map.md`, "Parts"), so Litestream runs in the guest, which holds no keys and cannot reach S3. How the replica leaves the guest is not built and not decided here: **unverified**, settled by the first measurement of U1. Candidates: a host-side route on the guest's existing relay; a file replica on a path the host can read. This is an engineering fact, not a question for the owner.

## 4. The epoch record, promotion and the old writer

**The record.** `{unit, epoch, writer server, replica prefix, the Litestream position it starts from, the hash of the witness's observation, issued at}`, signed. The time is information, not a fence. It is a small file at a fixed key in S3, copied to both servers and read-only on the witness. Doors read it; they never write it.

**Who signs it.** Unchanged from revision 3 and mission decision D3: three keys.

| Key | Held by | Signs |
| --- | --- | --- |
| root | the owner, offline | certificates for servers and for the promotion key; nothing else |
| promotion key | the owner and the server that writes the sign-in unit | epoch records |
| tape key (`platform-control`) | both servers | head receipts, as today |

The witness holds none. A stolen promotion key is revoked by the root.

**Exactly one writer at an epoch.** The replica prefix includes the epoch (`<unit>/e<N>/`). A promotion starts epoch N+1 on a new prefix from the position it restored; Litestream on the old server, if still running, writes to the old prefix, and nothing reads that prefix after the promotion. The promote command also stops the old server's service for that unit if it can reach it. If it cannot, the doors and the name (D4) do the fencing.

**Doors.** An effect leaves a computer through the gateway (model calls, search, fetch) [V] `internal/siterelay/routes.go` (the gateway's routes), the publish route [V] same file, port 8082 route `/internal/platform/texture/publications`, and mail. Today's stale-epoch refusal at the gateway: the gateway holds each computer's placement epoch in memory, loaded at start and pushed by vmctl when it bumps the epoch [V] `internal/gateway/placement_fence.go`; the placement row and its check live in PostgreSQL on home [V] `internal/placement/fence.go`. Revision 4 keeps that mechanism for computers (the placement epoch and the signed record are one number, the signed record being the proof of who raised it). It adds two things in U1: the publish route and mail verify the record, and mail reads it (from S3 or its cached copy) before a send and refuses to send when it cannot read it within a freshness bound that U1 sets and U2 measures. A partitioned old writer can therefore still send for up to that bound. This is stated, not hidden.

**Promotion refuses** unless (1) the position to restore from is the newest the S3 listing shows for the old prefix; (2) the witness's observation is attached; (3) a person gives the command. If the old server's disk survives, its local tail is set aside as an orphan file for a person to read; it is never merged.

**The old writer returns.** It reads the epoch record, sees it is stale, stops, and its store is set aside. It is reseeded by restore.

**Nothing promotes by itself.** There is no automatic failover in this design.

## 5. What a loss window means for effects

**The window.** For a unit under Litestream, a hard kill of the writer loses at most the writes of about the last 1.2 seconds on the measured settings [M]. A lost server (disk gone, not just a process) loses that plus the upload time to S3, which is unmeasured. It is not zero. The promoted server restores the replica and believes the world stopped there. The world did not.

**Which data the window applies to.** It applies to what lives in a Litestream unit: sign-in and mail files, and a computer's `state.db`. It does **not** apply to what lives in PostgreSQL on home: tape heads and receipts, owner acts, placements, the Autopaper object graph. That is covered by the daily dump (section 7). Nor to tape segments, which are files on home and are copied by restic at a cadence B2 sets. A computer's `state.db` is described as a rebuildable projection of the tape [V] `docs/system-map.md`; if every table in it can be rebuilt from the tape, a lost second of `state.db` is replayed from the tape when the tape is intact. Whether every table can is **unverified** (run memory is retired on a schedule [V] `internal/store/run_memory_retire.go`, so some of it is not on the tape for long). Treat `state.db` as truth for this section.

For each effect, what the promoted server believes, what the world believes, how the difference is found, and what is repaired or accepted:

| Effect | The promoted server believes | The world believes | How found | Repaired, refused or accepted |
| --- | --- | --- | --- | --- |
| **A model call that was paid for** | the call was never made, or its result never arrived, so a desk may ask again | the provider billed it | the gateway counts every call per computer and provider, per hour [V] `internal/gateway/call_tally.go`; spend is counted per provider per UTC day [V] `internal/gateway/paid_budget.go`. Calls in the hour of a promotion are compared with the computer's recorded calls by a person | **Accepted.** At most about a second of one computer's calls is paid twice. The owner's ruling is that too many model calls is a code problem to fix, not a limit (CLAUDE.md, Delivery). No idempotency key exists at the gateway that I found; **unverified** that none exists. The daily dollar budget is held by the gateway on its own server; whether the survivor's count carries over is **unverified**; at worst one day's budget is spent again, once |
| **A publish to the Autopaper object graph** | the revision is unpublished | the story's version n is public | publishing is idempotent on the revision: a story is one publication per (owner, source document), a version is the Texture revision number [V] `internal/platform/publication_versions.go` (header comment). The version row is in PostgreSQL on home, which a Litestream promotion does not touch | **Repaired by replay.** The follower re-publishes the same revision and gets the same version. **Unverified:** what the route does when the follower authored a *different* body under the same revision number after a lost second. If it serves the old one, a person reads the difference. If it replaces, that is a defect to find before U2. This is the case to test first |
| **A mail that was sent** | the mail is queued or unsent | the recipient has it | the provider's Idempotency-Key: for each send, a hash of the request body [V] `internal/maild/resend.go` (`resendSendIdempotencyKey`, header set at the send), and for the scheduled digest `choir_digest_<owner>_<date>` [V] `internal/maild/digest.go:87-90` with a run row that does not reopen a sent day [V] `internal/maild/digest_store.go:139`. A resend with the same body carries the same key, and the provider dedupes it for as long as it keeps keys (its window is **unverified**) | **Repaired for an identical body; accepted otherwise.** A mail regenerated with different text is a new send and goes twice. Inbound mail the provider delivered to the lost server in the window is lost to us; the provider's own retry rules decide whether it comes again. **Unverified** |
| **A spending grant** | no grant | the owner granted | a grant that spends the owner's money is an owner act on the tape (CLAUDE.md, Delivery). The act is a signed receipt that lives five minutes [V] `internal/owneract/owneract.go` (`TTL`) and is consumed inside the tape append in PostgreSQL on home, one grant to one event [V] `internal/platform/owner_acts.go:309-312` | **Not affected by this window,** because owner acts and the tape head are in PostgreSQL, not in a Litestream unit. They are exposed to the daily-dump window if home is lost (section 7). A grant is never replayed: the owner sees the account page and grants again |
| **A sign-in** (session, passkey, API key, account deletion request) | the session or key is unknown | the person holds it | the person is asked to sign in again; a key is refused until made again; a deletion request the person made is not pending (the deletion store is idempotent on the runner [V] `internal/auth/deletion_store.go`) | **Accepted,** with one note: a lost deletion request is the only one with a consequence beyond annoyance. The person's app shows no pending deletion, which is how they find it |

**The default (D1) is to accept the window and build no gate.** What the design does under the default: it states the window, counts it with a probe at U2 (a probe writes once a second; after a cut and a promotion the probe's count on the new writer is read against what was acknowledged), and builds nothing that makes an effect wait. The effect rows above are why that is reasonable: the one effect that cannot be taken back at all and is not covered by an idempotency key already in code is a mail with a regenerated body, and the window for it is a second.

**The alternatives, with their cost.**
- **Hold mail sends, publishes and spending until the replica confirms.** Litestream's library offers `SyncAndWait` and `SyncStatus`, but its authors call embedding unstable and it must use `modernc.org/sqlite` or mixed drivers lock each other [`research-sqlite-replication.md`]. Cost: embed the library in the services that send mail and publish, accept a delay of about the sync interval (default 1 second) on each such effect, and own an unstable interface. It protects only effects whose record is in a Litestream unit, which is mail and not the publish or the grant (those are in PostgreSQL). Its value is the smallest of the four.
- **Move sign-in and mail behind a consensus server (rqlite).** Synchronous by Raft quorum, so no acknowledged write is lost. Cost: the application stops opening a file and uses HTTP; the server is cgo; three nodes are needed to tolerate a failure, and two servers plus a witness that runs no Choir service is not three. It contradicts the owner's "keep the SQLite files as SQLite" and the mission's preserved rule.
- **A cheaper repair that exists in code:** make the one weak case strong by giving a regenerated mail a deterministic key (owner, kind, day, purpose) as the digest already has. This is a small orange change in `internal/maild/` and is not a gate. It is offered, not assumed.

## 6. The first unit, and the order after it

**First: the drill computer's store.** Mission default. Reasons: (1) an adversarial drill runs on the drill account only, never on the paper or the owner's computers (CLAUDE.md, Proof). Sign-in and mail serve everyone; cutting their writer off is a drill on real people. A computer's store can be cut off with no one else harmed. (2) Its `state.db` is a projection, so a loss is repaired by replay when the tape is intact (the unverified caveat in section 5 applies). (3) It is small: the drill computer's tape history is 0.2 million events against the paper's 16.6 million [V] `why-the-paper-is-82g.md` (scratch evidence). Its store size is **unverified**.

**Cost of this choice.** It starts with the one thing that is not built, the path from guest to replica (section 3), and with E1. If that proves slow, the alternative is sign-in and mail first, since they are host files with no guest transport; their drill could only be a planned promotion at a quiet hour, announced. I did not take it because the drill is then not adversarial.

**Order.**
1. Drill computer's store (U1, drilled at U2).
2. Sign-in and mail, one file at a time: mail first (an idempotent send makes its bad case smallest), then sign-in. Promoted in a window the owner names (D6).
3. The owner's own computer, after a planned promotion has been rehearsed.
4. Other ordinary computers, in order of store size, each only when its first-snapshot staging (about 0.8 of its store, section 3) fits free disk on its volume.
5. The paper last, and only when its store is small ([the paper at scale](../definitions/choir-autopaper-at-scale-2026-12-08.md), station F1). Until then the paper is protected by its snapshot plus the tape tail in S3 (B2), not by Litestream. Its first snapshot since 2026-11-26 was taken at 04:42Z on 2026-12-08: 87.9 GB of store in 11 minutes 15 seconds, 17,918 of 20,968 chunks uploaded, publishing continued [M] (`paper-first-snapshot.md`). A restore at that size is not proved [V] `docs/system-map.md`, "Snapshot capture".

## 7. What "home" still means

The owner asked whether home can be "gotten rid of entirely or really minimized". After this design, and with only the stations of the mission:

**No longer in one place, or no longer travelling:** the one-time move of home's state and the switch of home (retired, R1); the tape moving between machines (it stays where it is and is copied to S3); the sign-in and mail files as single points (replicated); computers' stores (replicated, in step 1 and 4 above); the cold history (in S3).

**Still in one place:**
- **PostgreSQL on home, databases `control` and `graph`** [V] `docs/system-map.md`: the placement and epoch rows, the tape heads and the 29 GiB of receipts, owner acts, the Autopaper object graph. Backed up by the nightly dump [V] `scripts/off-host-backup.sh` (pg_dump to the off-host repository) and, after B2, to S3. A loss of Node B restores PostgreSQL from the last dump: **up to a day** of heads, acts and graph. This is not a window of seconds, and the mission's finish line says seconds.
- **The services on Node B:** the proxy, vmctl, corpusd, the gateway, maild. That a computer on the survivor can append its tape, call a model, publish or send mail while Node B is down needs those services running on Node A against restored data. Today only Node B runs them [V] `docs/system-map.md`, "Parts". That "both servers run every service" is therefore the intent, not a fact.
- **The tape's append path:** a computer on Node A appends through corpusd on home [V] `internal/siterelay/routes.go` (the corpusd routes). Revision 3 moved the append into the computer's own unit with a follower; revision 4 does not, because the mechanism it needed is the hand-built log that was dropped.

**What this means.** With the mission's stations, the loss of one server is survived for the Litestream units within seconds, for cold data within the backup cadence, and for PostgreSQL within a day, and only if the home services can be started on the other server. That last is the real remaining content of "home". Naming it is forced by the evidence, not by a new wish: see decision D8 and the list for the mission file. A person's own machine (P1) and the witness do not change it.

## 8. Keys, receipts, cold storage, the fork rule, the person's machine

**Keys (owner, 2026-12-08: "Yes, sign and key may live on every host").** Both servers hold the one tape key. The guest accepts exactly one key id and refuses any other [V] `internal/selfdev/credentials.go:836-847` (`PlatformKeyResolver`); the host side already resolves several keys each valid for a range of sequences [V] `internal/platform/control_keys.go`. So a key per server would break every running guest, and the design does not do it. The witness holds no signing key. A revoked key's receipts: a receipt is valid if its key was valid at its sequence and no revocation with an earlier point exists; receipts between a suspected compromise and the revocation are marked suspect and need a second signature for checkpoints, owner acts and publications in that window. This was revision 3's rule and is unchanged.

**Receipts (owner: "Yes, receipts may be compacted or re-derived").** Receipts stay in PostgreSQL on home and are not moved by this design, so the ruling is not used yet. A compact form exists [V] `internal/platform/receipt_compaction.go`. The ruling applies if the tape append ever moves into a computer's unit.

**Cold storage in S3 by restic.** The owner said "we can just back up the computer to S3. We can use AWS CLI for that." I used restic over the same bucket, not the CLI alone, because restic encrypts before it leaves the machine, deduplicates the repeated snapshot chunks, and prunes by policy; a plain CLI copy does none of those, and the bucket would hold plaintext. The owner then saw the repository initialised and saved its password. If the owner meant the AWS CLI and nothing else, station B2 changes tool and nothing else; encryption and de-duplication would then have to be done another way or given up.

**The fork rule, as the direction file explains it.** The ontology says a forked computer is a new sibling with its own ComputerID, event chain and freshly minted identity, whose results reach other computers only through publication and adoption [V] `docs/computer-ontology.md`, "Naming Rules". A person's own machine running their computer is not a fork: it is the same computer, another realization, which the ontology already allows ("The user should not have to care which realization serves the computer"). The rule that remains is that one realization writes at a time. So a personal machine may be the writer if the handoff is explicit: a final sync, the old writer stopped and fenced by the epoch, a restore, a promotion. If the handoff is lost and the machine returns with a store the servers do not recognise, it is **not merged**; it is a fork, a new computer. Nothing established gives a safe two-way "laptop becomes writer" without changing the application [`research-sqlite-replication.md`, recommendation C], which is why the handoff is explicit and not automatic. Credits are for hours served as writer, proved later (P1).

**Alike.** A tool or service one server has, the other has; a difference carries a reason in the nix module. The first case is restic (B1).

## 9. Decisions for the owner

The seven decisions are the mission file's, with its defaults; nothing is added except D8, forced below.

| # | Question | Options | Default | What the design does under the default |
| --- | --- | --- | --- | --- |
| D1 | Is a loss of about a second of writes on a hard kill acceptable for sign-in and mail? | accept; hold mail sends, publishes and spending until the replica confirms; move sign-in and mail behind a consensus server | accept the stated window and build no gate | states the window, with its conditions (section 3); lists what each effect means (section 5); counts the loss with a probe at U2; builds no wait. Offers, and does not assume, a deterministic key for a regenerated mail |
| D2 | While one server is down, which acts need the owner's override? | mail and spending wait, the paper's publishing has a standing override recorded once; everything continues; everything that leaves a computer waits | mail and spending wait; the paper's publishing gets a standing override | holds mail and spending, and publishes for the paper under the recorded override. The reason differs from the mission file's: a survivor's writes to a Litestream unit still have a copy in S3, about a second behind. What has one copy is what is in PostgreSQL and the tape tail between backups, which is where owner acts and heads live |
| D3 | Who holds the key that signs an epoch record? | the sign-in unit's writer and the owner, root offline; the offline root signs every promotion; the witness | the sign-in unit's writer and the owner; the root offline | three keys (section 4); the witness holds none |
| D4 | How does the public name follow a promotion? | health-checked DNS under one name; a floating address | health-checked DNS, one name; nothing is changed at the DNS without the owner | the promote command prints the change and does not make it; the health check includes the epoch record (a name that follows a partitioned old writer defeats the fence) |
| D5 | Is the cold store's password on both servers, or split so no single server can read every computer's history? | keep; split now | keep until an organisation's scope exists, then split | both servers and the owner hold it. **Anyone who takes over a server can read every computer's history in S3.** The bucket's key cannot delete old versions, so a taken-over server cannot destroy the cold copy within 30 days, but it can read it |
| D6 | What window may the unplanned-loss drill use, and on what? | drill account on a named night; a real server on a named night; never on the live system | the drill account only; no real server is cut off until the owner names a window | U2 runs on the drill computer only; the sign-in and mail promotion is planned and announced |
| D7 | When may the nightly backup on the other server be deleted? | after B3 passes; keep both for good | keep it; ask again when B3 has passed twice | nothing is deleted |
| D8 | **Forced by the evidence, not in the mission file.** Is a loss of up to a day of PostgreSQL (heads, receipts, owner acts, placements, the Autopaper graph) acceptable if Node B is lost, until a station replicates it? | accept for now; add a station for PostgreSQL's own established replication (a streaming standby on the other server with its log archived to S3); move the append off PostgreSQL | accept for now, stated plainly in every report, and add the station to the mission | the finish line's "seconds" is narrowed to the Litestream units. The candidate tools are pgBackRest and WAL-G; whether either fits our NixOS and PostgreSQL 17 is **unverified** |

D8 is forced by section 7: without a rule for PostgreSQL the mission's finish line is false for the thing that makes home home, and the owner should know that before ruling on D1.

## 10. What is measured, and what is assumed

**Measured** (conditions in section 3): the loss window, the checkpoint stall and its four sources, the first-snapshot staging, the cost, the restore rate, and the paper's first snapshot (87.9 GB in 11 minutes 15 seconds).

**Read in code:** the effect doors and their idempotency keys (section 5), the epoch fence at the gateway, the one tape key id in the guest, the owner-act receipt and its consumption, the nightly dump.

**Assumed, not measured:** that the window with an S3 replica is the measured one plus an upload time of the order of a second; that desk load does not change the loss; that Litestream's one-destination limit holds for 0.5.19 as the research notes say; that a restore of the largest ordinary computer from S3 takes minutes; that a guest can send its replica out; that the witness's size is enough; that the sign-in and mail files can be replicated with the same settings as the store.

## 11. What this design does not do

- **No automatic failover.** A person promotes. The witness watches and records.
- **The paper's store is not replicated** until it is small. Its protection is a snapshot plus the tape tail in S3. A restore at the paper's size has not been run.
- **A taken-over server can read S3** under default D5.
- **The survivor's writes have one copy in some places.** For a Litestream unit the second copy is S3, a second behind. For PostgreSQL and for the tape tail between backups the survivor's writes have one copy until the other server returns.
- **PostgreSQL on home is still one place** (section 7). So are the home services and the tape's append path.
- **It does not lose nothing.** A hard kill loses up to about a second of writes in a Litestream unit; a lost server loses that and an upload time not yet measured.
- **It does not fence a partitioned old writer completely.** It can still act for up to the freshness bound of section 4.
- **It does not give a person's own machine live two-way writing.** The handoff is explicit.
- **Nothing here is built.** The design is evidence for the mission file; the stations build it.

## 12. The stations this implies

The mission file's stations (docs/definitions/choir-durable-hosts-2026-12-08.md) and what this design needs of each:

| Station | What this design needs |
| --- | --- |
| B1 | restic on both servers, one module; the first case of "alike" |
| B2 | each computer's newest verified snapshot plus the tape tail, and the nightly backup including the PostgreSQL dump, to S3; the paper's protection in section 6 |
| B3 | a restore drill from S3 on the other server; it is also the proof that PostgreSQL can be restored (section 7) |
| C1 | the witness: prober, append-only observation log, a timer that restores the small files from S3 and checks them; no service, no traffic, no key |
| E1 | no explicit checkpoint in the four places of section 3, and a read of every path that changes the journal mode of a live file; the durability each checkpoint was there for is proved another way |
| U1 | a first unit replicated to S3 by Litestream; the signed epoch record; stale refusal at the gateway, the publish route and mail; a promote command with its refusals; a lag alert; the path by which a guest's replica leaves the guest |
| U2 | the drill: a probe writes once a second, the writer is cut off, the follower promoted, the loss counted, the old writer refused; first planned, then unplanned, on the drill account |
| N1 | a server keeps itself clean: needed because a Litestream replica is about three times its database until retention, and local staging is 0.65 to 3.7 GiB |
| R1 | the shipping code, the state-move program and the switch of home removed |
| T1 | deploys one server at a time, after a promotion is rehearsed |
| P1 | a person's own machine as writer or follower, by the explicit handoff of section 8 |

### For the mission file

The mission file was not edited. Where the design implies a station it lacks, or the reverse:

1. **Missing: a station for the home services and PostgreSQL on the other server** (the proxy, vmctl, corpusd, the gateway, maild, and PostgreSQL restored or replicated there). Without it the finish line's "either server can be lost and every person's computer, sign-in and mail come back on the other" holds for the Litestream units only; U2's drill on a computer needs corpusd and the gateway to answer on the survivor. This is decision D8's station.
2. **Missing or unstated: the tape tail's cadence.** B2 says "within the stated bound of its head" and the "seconds" of the finish line cannot hold for the tape unless the tail is copied continuously. `internal/tapefollow` pulls a computer's tape bundle with a GET [V] `internal/tapefollow/client.go`; whether it can serve server to server is **unverified**. Either B2 names a cadence or the finish line is narrowed.
3. **D2's "why" is wrong for Litestream units.** It says the survivor's writes have no second copy; with S3 as the replica they do, about a second behind. It is true of PostgreSQL and the tape tail.
4. **U1's scope should name the guest-to-replica path** and the witness's restore timer; and say the replica destination is S3 (one destination per database).
5. **E1's scope should add** `internal/store/compact.go:467,746` and `internal/store/snapshot_to.go:263` to be read for journal-mode changes on a live file.
6. **The conjecture's `delta_o`** (a store grown to the largest ordinary computer under scripted load) should also measure an S3 replica, not a file replica, because the file replica of the experiment sits on the same disk and does not survive a lost server.
7. **No station for the test of the publish route against a different body under the same revision number** (section 5). It is small and belongs in U1 or U2.
8. **"Goodharting" line:** the mission says a witness that carries traffic is a defect; the owner's words say "routing". Section 2 flags this for the owner's correction; the file should carry the same flag.
