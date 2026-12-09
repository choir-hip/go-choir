# Hosts as peers: two servers, a PostgreSQL standby, a witness and object storage (2026-12-08)

Standing: undecided | kind: wanted | settled-by: the owner's verdict on the open questions of section 9 and the deployed proofs of stations P1, P2, TF, U1 and W-DNS of docs/definitions/choir-durable-hosts-2026-12-08.md

Revision 10. It applies the owner's rulings of 2026-12-08, about 23:00Z (D1 to D9, recorded in [the direction](owner-direction-three-hosts-and-a-minimal-home-2026-12-08.md) by the lead), answers seat 2's review of revision 8 (section 0b), and corrects revision 9 on a measurement: a commit waiting for the standby becomes visible on the primary after a cancel, a terminate or a restart (section 3). Revision 9 moved the fence into PostgreSQL after revisions 7 and 8 fenced from outside it (a start check, then a systemd lease) and each review found a way around them. Revision 10 keeps that frame and rests it only on what PostgreSQL guarantees: **no explicit acknowledgement until the standby has the write**. Nothing acts on a write the standby has not confirmed, and the only way to stop needing the standby is to win the next epoch by an S3 conditional write. There is no lease and no clock in the fence. Station P1 is built in lane `pg-standby` to its own note, `docs/design/postgres-standby-and-wal-archive-2026-12-08.md` (the P1 note). Earlier revisions and their dispositions are in git. Revision 10 has not been reviewed; seat 2's review of revision 9 had not arrived when it was written.

**[V]** read in the code at origin/main. **[H]** read on home by the lead or the coordinator, 2026-12-08. **[D]** read in PostgreSQL 17's documentation, section 26.2.8, fetched 2026-12-08. **Unverified** means not checked. **[M]** means measured, with its conditions. [D] also covers PostgreSQL 17's `synchronous_commit` (section 19.5.1) and `pg_rewind` reference pages, fetched the same day.

## 0. The delta from revision 6.1 (revision 7; revisions 9 and 10 widen the synchronous row to every write and add the confirmation, Q1)

| What changes | Why (the ruling) |
| --- | --- |
| Sign-in (`auth.db`) and mail (the routing `mail.db` and one `mail.db` per user) move into PostgreSQL; the survivor has them through the streaming standby | D5b: "Move sign-in and mail into Postgres" |
| A PostgreSQL 17 streaming standby on Node A and a WAL archive to S3, built now in parallel: station P1 (pgBackRest, chosen in the P1 note) | D8: "Start now, in parallel"; D2's answer |
| Litestream, the S0 slice, station E1 and the rename-path work are retired: after P2 no SQLite file on home needs them (section 1) | D5b and what follows from it |
| Synchronous commit per transaction for spend, mail sends and owner acts only; outward effects through an outbox with idempotency keys | D2's answer |
| "Mail and spending wait for the owner" applies only to a restore from S3 when both servers are lost | D2's reading; default kept for that case |
| The epoch record is signed by home's writer or by the owner; the root key is offline | D3: "Home server and owner" |
| Promotion: sign the record, fence the old primary, promote the standby, flip DNS; the old primary rejoins as a standby | D2's answer; D4 |
| The witness flips DNS automatically on a verified record; it holds no signing key, no data and no AWS access (its role has no policies: an owner act of 2026-12-08), and a Cloudflare credential | D4; D9: "Watcher, no data" |
| The loss is accepted once measured on the real servers; no gate | D1 |
| Drills: synthetic first, then the drill account; no real server cut until the owner names a night | D6 |
| The old nightly repository is deleted only after the first proved S3 restore, by an owner-confirmed act | D7 |
| The restic password stays on both servers until organisations | D5a |


## 0b. Seat 2 on revision 8, the measurement on revision 9, and what changed

| # | Finding | Disposition | Where |
| --- | --- | --- | --- |
| B1 | The lease can be renewed from a stale peer cache; both servers can hold it | **Dissolved.** There is no lease. The right to act on a write is the synchronous standby's report that it flushed past it (section 3's confirmation), which a promoted standby no longer gives the old primary | 3, 4 |
| B2 | `BindsTo` does not stop PostgreSQL within L; a hung unit, a slow stop, a reboot or a suspended clock keep the old primary serving | **Dissolved.** Nothing depends on a unit stopping or on time. An old primary that keeps running can commit and even expose rows (row M1), but cannot confirm any, and cannot win the alone record. After a reboot the boot rule does not start its PostgreSQL unless the newest record names it | 3, 4 |
| B3 | The outbox releases on `flush_lsn`: a flushed, unacknowledged commit releases an effect; the survivor never releases unreleased rows; `pg_current_wal_insert_lsn()` is not the commit LSN | **Accepted; the rule is replaced.** The sender claims a row in its own transaction and sends only after the claim is **confirmed**: the commit returned without error and the synchronous standby's `flush_lsn` has reached `pg_current_wal_flush_lsn()` read after that commit (so the LSN is at or past the commit record, never the insert position inside the transaction). On the survivor, a claimed and unsent row is sent with the same key and an unclaimed row is claimed: at least once, deduplicated by the act's key. An act that reached the standby counts as done even if its confirmation was lost | 3 |
| B4 | The minimum-LSN gate uses the archive end, not what the standby received | **Accepted.** Before `pg_promote` the standby's receiver is stopped and the command requires `pg_last_wal_replay_lsn() >= pg_last_wal_receive_lsn()`, and at least the archive's end. Under section 3 every acknowledged commit is in what the standby received | 4 |
| B5 | The witness can flip to an older N+1 or a lagging server | **Accepted, and demoted.** The flip now needs a fresh attestation (signed within 2 minutes of the witness's clock) naming the newest record the server itself has read from S3, its replay LSN at promotion compared with the record's minimum, and no higher record from the other server. More important: a wrong flip is now an outage, not a second writer, because a server that is not the current writer cannot acknowledge (section 3) | 5 |
| B6 | Deletions and revocations lose their cold path; a both-lost restore resurrects them | **Accepted.** Each ledger line and each revocation is also written to S3 as its own object, created only if absent, in the Object Lock bucket (`deletion/`, `revoke/`); a restore from S3 applies them before serving (revision 6's objects, for the cold path only) | 3, 11 |
| B7 | A taken-over witness can point the name anywhere in the zone | **Accepted as true.** A zone-scoped token cannot bound the address. Mitigation: a CAA record bound to our ACME account (RFC 8657 `accounturi`) set where the witness's token cannot edit it, so no certificate can be issued to another address's operator; whether CAA lookup through the CNAME reaches a record outside the witness's zone is **unverified**. The residual is Q3 | 5, 9 |
| N1 | S3 outage plus an unreachable peer stops a healthy home | **Changed and stated.** Home now pauses only if it loses the standby **and** cannot reach S3 to win the next epoch alone | 4 |
| N2 | No manual DNS fallback | **Accepted.** The owner can always set the record by hand; the witness's flip is a convenience on top | 5 |
| N3 | Placement epochs bumped after promotion | **Accepted as harmless now**: the old primary cannot confirm, so the bump orders computers, it does not fence the database | 4 |
| N4 | CNAME flattening at the apex unverified | **Accepted**, still unverified | 5 |
| M1 | **Measured on revision 9** [M]: a commit waiting for the standby becomes visible on the primary after `pg_cancel_backend`, after `pg_terminate_backend` (both with "The transaction has already committed locally, but might not have been replicated to the standby"), and after a crash and restart; revision 9 assumed it stayed invisible and our code never cancelled | **Accepted; the fence is restated.** It rests only on PostgreSQL's documented guarantee, quoted in section 3: no explicit acknowledgement until the standby has the write. Cancels cannot be ruled out (`statement_timeout` is set in three places [V]; context cancellation in pgx; an operator). So visibility is not the fence; **confirmation** is, and nothing acts without it: replies, receipts, the outbox, readers that act | 3 |
| M2 | What stops anything acting on a commit that became visible only locally | **The confirmation function**, used by every acknowledging path (auth, maild, the proxy, the gateway, corpusd's append and receipt) and by the outbox's claim. Readers that only display are not fenced: a stated residual | 3, 10 |
| M3 | What happens to the old primary's extra commits | **Discarded at rejoin by `pg_rewind`**, quoted from its reference page, after the divergent WAL is copied aside with a transaction list for the owner; never replayed. Lost: commits no one was told succeeded, and what a person was only shown there | 4 |
| M4 | The boot rule after a crash restart | **Changed.** A server the newest record does not name never starts PostgreSQL; it rejoins. A server it does name starts, and its recovered-but-unconfirmed commits stay unconfirmed until the standby streams them or it wins alone | 4 |

## The recommendation

- **Two servers run computers, configured alike.** Node B is home: PostgreSQL's primary and the home services. Node A carries the standby.
- **The fence is in PostgreSQL's one guarantee.** A write is confirmed only when the synchronous standby reports it flushed, and nothing acts on an unconfirmed write (section 3). An isolated old primary can commit and even expose rows, but it can confirm none of them.
- **S3 is the arbiter.** The next epoch is one object, created only if absent. Home wins it to run without its standby; the owner wins it to promote the standby. Exactly one can.
- **Every piece of durable product state on home is in PostgreSQL, or in a file station TF copies, or in restic.** S3 holds restic and pgBackRest's encrypted backups and archive.
- **The witness follows.** It flips the public name to the current writer; a wrong flip is an outage, not a second writer.

## 1. Where the state is, and what carries it

**PostgreSQL today [H]:** `control` about 30 GB, `graph` about 21 GB; `wal_level=replica`, `archive_mode=off`, no standby, `synchronous_commit=on` (a local flush, no standby being named).

**Sign-in today [V].** `internal/auth` opens one SQLite file (`internal/auth/store.go:341-361`); neither `internal/auth` nor `internal/maild` has a PostgreSQL path. 19 tables; 28 transaction sites, 122 `Exec` calls, 8 SQLite-dialect constructs in 12,061 lines of non-test code. **Every opener of `auth.db`** (from `git grep`, non-test): `cmd/auth` (service, `deletion_ops`, `restore_check`); `cmd/demo-account`; the proxy (`internal/proxy/handlers.go:440`, `PROXY_AUTH_DB_PATH`); vmctl, through `VMCTL_RETENTION_AUTH_DB_PATH` (`cmd/vmctl/main.go:199,1006`), for ownership and retention (`internal/vmctl/ownership.go:1283-1286`), account deletion (`account_deletion.go:72-101`) and the pulse (`pulse.go:564`); `internal/purgeguard` read-only (`purgeguard.go:103-111`); `internal/accountpurge`; the deletion paths of the gateway (`internal/gateway/handlers.go`), maild (`internal/maild/account_purge.go`) and the platform (`internal/platform/account_purge.go`, `tape_purge.go`), which name it in the purge protocol (whether each opens it or is handed the record is for P2a to read); and outside Go, `scripts/off-host-backup.sh`, `scripts/off-host-restore-drill.sh`, `scripts/verify-host-hardening.py`, `scripts/proofs/fp8-image-jailer.sh`, and the file modes in `nix/choir-home.nix:2726-2728`.

**Mail today [V].** A routing database (`internal/maild/store.go:241-242`) and one `mail.db` per owner, created on demand (`store.go:283-311`); 22 tables; 14 transaction sites, 66 `Exec` calls, 28 SQLite-dialect constructs. **Outbound attachments are files** (`internal/maild/attachments.go:215-230`); inbound is unverified. Opened by `cmd/maild` and `cmd/maildctl`.

**The interim.** Until P2 cuts over, sign-in and mail are copied only by the nightly `sqlite3 .backup` [V] `scripts/off-host-backup.sh:537-546`: up to a day of loss if home is lost. Litestream is not built for that interim.

**The SQLite files on home, and where each goes** (inventory read on home [H]; per-user paths not named):

| File class | Size | What it is | Where it goes |
| --- | --- | --- | --- |
| `auth/auth.db` | 2.0 MB | sign-in, sessions, keys, deletions | **PostgreSQL** (P2a); the file kept read-only until a proved cutover |
| `mail/mail.db` | 2.2 MB | mail routing, digest runs | **PostgreSQL** (P2b); same |
| `mail/users/<user>/mail.db` (one per user, 19 files) | 88 KB to 11 MB | each owner's mailbox | **PostgreSQL** (P2b), one table set keyed by owner; same |
| `offhost-backup/staging/sqlite/{auth,mail}.db` | 2.0, 2.2 MB | the nightly copies | **retired** at P2's cutover, not before |
| `gateway/search-health.db` | 44 KB | provider health and backoff [V] `internal/gateway/searchplane/sqlite_health.go` | **keep, restic only**: a cache; relearned on the survivor |
| `platform-artifacts/capture-fts/*.db` (34 files, one 1.4 GB) | about 1.5 GB | captured pages' full-text index | **cache, rebuilt** by corpusd's catch-up [V] `scripts/off-host-backup.sh:220`; rebuild time on the survivor unverified |
| `source-service/sourcecycled.db` | 18 MB | the retired source service's file | **keep, restic only**; no code on main opens it; deleting it is the owner's act |
| nix db, fetcher and binary caches | 57 MB and below | the system's own | **rebuilt** from the flake |
| codex `logs_1.sqlite`, `state_5.sqlite` | 4 KB | a tool's local state | **ignore** |
| searx caches in the unit's private tmp | under 100 KB | search engine cache | **discarded** |

**What the standby does not carry, and what carries it.**

| State on home outside PostgreSQL | Carried to the survivor by |
| --- | --- |
| tape segments (heads and receipts are in PostgreSQL) [V] `docs/system-map.md` | **TF**, near-continuously |
| the account-deletion ledger [V] `runner.go:150-155` | **TF** |
| the gateway's day spend, a JSON file [V] `internal/gateway/paid_budget.go:122-139` | P2d makes it a row |
| mail attachments | P2b moves them into PostgreSQL |
| the platform file store (`platform-artifacts`, its snapshot chunks), `files`, `records/ownerships.json`, `gateway-identities.json`, `auth-signing`, the key directory, `secrets` and unit environment files [V] `scripts/off-host-backup.sh:259-279` | restic, at its cadence (B2); restored by B3. Secrets and keys are on both servers by provisioning where the owner's rulings allow |
| guest images of computers on home | each computer's snapshot plus tape tail in S3 (B2) |


## 2. The parts

| Part | Holds | Must not |
| --- | --- | --- |
| Node B (home) | PostgreSQL primary; home services; tape segments; its writer key, certified by the root | confirm a write its standby has not flushed, unless it holds an "alone" record |
| Node A | the standby (P1); computers; its writer key | write PostgreSQL while a standby; start PostgreSQL as primary unless the newest record names it |
| S3 | restic; pgBackRest's encrypted backups and archive; `epoch/`, `deletion/`, `revoke/` (in the Object Lock bucket once the owner creates it; until then in the main bucket under a deny of delete, delete-version and lifecycle changes) | be reached by the witness |
| Owner's machine | the owner's key; the promote command | — |
| The witness | prober, append-only record, public keys, high-water mark, a map of server id to address, a Cloudflare token for one dedicated zone | hold data, a signing key or any AWS access |

**S3 access.** Both servers read and write S3 with B1's credential: pgBackRest reads (the standby's `archive-get`, `info`, retention) and so does the epoch reader. Both hold the archive's cipher key, since the survivor must decrypt (P1 note). D5b's "write-only for servers" is not met literally: Q4.

## 3. The fence: nothing acts on a write the standby has not confirmed

**What PostgreSQL 17 says [D].**
- `synchronous_commit` (section 19.5.1): "When set to `on`, commits wait until replies from the current synchronous standby(s) indicate they have received the commit record of the transaction and flushed it to durable storage."
- "Synchronous Replication", section 26.2.8.4, "Planning for High Availability": "Such transaction commits may never be completed if any one of the synchronous standbys should crash." And: "If primary restarts while commits are waiting for acknowledgment, those waiting transactions will be marked fully committed once the primary database recovers. There is no way to be certain that all standbys have received all outstanding WAL data at time of the crash of the primary. Some transactions may not show as committed on the standby, even though they show as committed on the primary. The guarantee we offer is that the application will not receive explicit acknowledgment of the successful commit of a transaction until the WAL data is known to be safely received by all the synchronous standbys." And: "If the primary is isolated from remaining standby servers you should fail over to the best candidate of those other remaining standby servers."
- Neither page says what a cancel does.

**What was measured [M]** (the coordinator, 2026-12-08, PostgreSQL 17.11, `synchronous_standby_names` naming a standby that does not exist; the script and its output are in the lead's scratch, not in the repository):
- in the steady wait another session sees nothing, and the waiter's `wait_event` is `SyncRep`;
- `pg_cancel_backend` on the waiter: `WARNING: canceling wait for synchronous replication due to user request`, `DETAIL: The transaction has already committed locally, but might not have been replicated to the standby.`, and the row is visible to other sessions;
- `pg_terminate_backend`: the same detail, the connection closed, the row visible;
- an immediate shutdown and restart with the standby still missing: the row is visible after recovery.

**So revision 9's fence was wrong as stated.** An old primary *can* expose and keep commits its standby never got: by a cancel, a terminate or a restart. Cancels cannot be ruled out in our system: statements already set `statement_timeout` [V] `internal/placement/store.go:520`, `internal/platform/vector_search.go:328`, `vector_neighbours.go:415`; a Go context cancelled during a query makes pgx send a cancel request (pgx v5 [V] `go.mod:17`; the behaviour itself **unverified**); an operator can cancel. The only guarantee PostgreSQL gives is the one quoted: **no explicit acknowledgement until the standby has it**. The fence must rest on that and on nothing else.

**The fence, restated.** A write is **confirmed** only when the synchronous standby has reported flushing past it. Nothing acts on an unconfirmed write: no reply that says "done", no receipt, no outward effect, no derived write. An old primary cut off from its standby can commit and expose rows, but it cannot confirm any of them, and the only way to stop needing the standby is to win the alone record in S3 (section 4), which it cannot do once the promotion record exists.

**The confirmation (one function in the store layer of every home service).** After the commit returns without error, the caller reads `L = pg_current_wal_flush_lsn()` and then requires a row of `pg_stat_replication` with `sync_state = 'sync'` and `flush_lsn >= L`, waiting for it up to the caller's deadline. `L` is read after the commit, so it is at or past the commit record; it may include later commits, which makes the wait longer, never shorter. A commit that returned with the cancel warning, an error, a lost connection or a deadline before the confirmation is **not confirmed**, and the caller says so ("not confirmed; it may or may not have happened"). In alone mode (section 4) the confirmation is instead "this server holds the alone record it won". Synchronous commit stays on for every write (Q1): it makes the confirmation immediate in the steady state and pauses writers when the standby is gone. Whether the walsender's reported flush position is already past `L` the moment the synchronous commit returns, so that the read costs no extra wait, is **unverified**; P1 measures it.

**Who must confirm.**
- **Replies to callers.** Every path that tells a person, a guest or another service that a write succeeded: the HTTP handlers of auth, maild, the proxy and the gateway, and corpusd's tape append and its receipt. A tape receipt is issued only for a confirmed append.
- **The outbox (B3).** An outward effect is a row written in the act's transaction, with an idempotency key from the act (owner, kind, act id). The sender claims a row in its own transaction and sends only after the claim is **confirmed**. On a promoted survivor it sends every claimed, unsent row with the same key and claims every unclaimed one: at least once, deduplicated by the provider on the act's key. Mail already sends a key [V] `internal/maild/resend.go:183-187`; the digest a deterministic one [V] `internal/maild/digest.go:87-90`; how long the provider keeps keys is unverified. An act that reached the standby counts as done even if its confirmation was lost; the person sees it in their history. A retry under a new act id can happen twice; client-made act ids remove that where a client exists (P2d).
- **Readers that act.** A process that reads a row and causes an outward effect or a write does it through the outbox or a confirmed write, so a locally visible, unconfirmed row on an old primary leads to nothing that leaves it.
- **Readers that only display are not fenced.** On an isolated old primary, a person or a guest may be shown a row that does not survive the failover (a mail that was being sent, a changed setting). Nothing they do there is confirmed. This is a stated residual (section 10), shortened by the boot rule after a restart and by DNS moving away.

**The cost.** Every write waits for one round trip to Node A plus the confirmation read: **unmeasured**; P1 measures both under load. When the standby is lost, writes pause until home wins the alone record: the time to detect the loss (`wal_sender_timeout`, default 60 s, or P1's check) plus one S3 write; longer only if S3 is unreachable too.

**The cold path (B6).** A restore from S3 when both servers are lost loses what was not archived (`archive_timeout=300`). Each deletion-ledger line and each revocation (a session, an API key, a passkey removal) is also written as its own object under `deletion/` or `revoke/` in the Object Lock bucket, created only if absent, after the act is confirmed. A restore from S3 lists them with versions (a delete marker or a gap is "unknown: refuse and tell the owner") and applies them before serving. After a restore from S3, **mail and spending wait for the owner** (D2).

**The loss, in one table.**

| | Failover to the standby | Restore from S3 (both lost) |
| --- | --- | --- |
| A confirmed write | present | lost if not archived |
| A write committed and not confirmed | present if the standby received it; otherwise discarded at rejoin (section 4) | as archived |
| Outward effects | at least once, by the act's key; never for an unconfirmed act | mail and spending wait for the owner |
| Deletions and revocations | present (confirmed) | re-applied from their S3 objects |
| Tape segments | as TF left them; the rule of section 4 | restic's cadence |

D1: the round trip, the confirmation wait, the pause on losing the standby, TF's lag and the archive position are accepted once measured on the real servers; no gate.

## 4. The epoch record, the arbiter and promotion

**The record.** `{unit, N, writer server, mode, the minimum LSN to promote from, issued at, the witness's last observation or "witness unreachable"}`, signed, all fields bound. The unit is home (PostgreSQL's primary and the home services move together). `mode` is **paired** (the writer has a synchronous standby) or **alone** (it does not). One object per N, `epoch/<unit>/<N zero-padded>`, created only if absent (S3 `If-None-Match: *`; unverified, U1 tests it). **The conditional create on N+1 is the arbiter**: whoever creates N+1 first decides it; every other writer of N+1 is refused.

**Who signs (D3).** A writer key on each server and the owner's key, each certified by the offline root. A record N+1 is valid if signed by the owner's key, or by the writer key of the server that record N names. A standby cannot promote itself. A taken-over home can sign anything at N+1: the cost D3 accepted. A versioned root set in the same prefix revokes keys; readers keep the highest version seen.

**Readers.** Each server polls S3 and serves the chain and the root set on its health route. Every reader keeps the highest N seen and never lowers it; two valid records at one N, a lowered N or a delete marker over the newest object is "unknown: refuse and tell a person". A reader that has never seen a record refuses.

**The transitions.**
- **Home loses its standby.** Its writes pause (section 3). Home's writer signs N+1 `{writer home, mode alone}` and creates it. If it wins, it empties `synchronous_standby_names`, reloads, and the waiting commits complete. If it loses (the owner created N+1 first), it stays paused and never acknowledges again. If it cannot reach S3, it stays paused.
- **The standby returns.** It catches up; home names it in `synchronous_standby_names` again; once the standby's replay has passed the LSN at which home resumed synchronous commit, home signs N+2 `{writer home, mode paired}`.
- **Promotion** is allowed only from a **paired** record. From an alone record the standby is behind by an unknown amount, so the promote command refuses; the owner's choice is then to wait for home or to restore from S3.

**Promotion, in this order.**
1. **Stop the standby's receiver** (the promote command, on Node A).
2. **Sign and create record N+1** `{writer Node A, mode alone, minimum LSN}`: by home's writer in a planned move (after home has stopped its writes, with its final LSN), by the owner when home is lost (with the standby's receive LSN). If the create fails, someone else decided N+1: stop and read it.
3. **Catch up and promote.** The command requires `pg_last_wal_replay_lsn() >= pg_last_wal_receive_lsn()` and at least the record's minimum and the archive's end (fetched by `archive-get`), then runs `pg_promote`. P1 must configure `archive_mode=on` on both servers, so the promoted server archives on its new timeline. The home services start only after reading N+1 naming their server. Placement epochs are raised for computers whose writer moves, by `BumpEpochFenced` [V] `internal/vmctl/placement_fence_push.go:26-35,138-150`: an ordering of computers, not the database fence.
4. **Attest.** The survivor serves, signed by its writer key and renewed every 30 seconds, `{unit, N+1, role primary, timeline, replay LSN at promotion, the newest record it read from S3 and when}`, only while `pg_is_in_recovery()` is false.
5. **DNS**, by the witness (section 5), or by the owner by hand.
6. **Rejoin: the old primary's extra commits are discarded.** Everything the old primary committed that the standby did not receive (by a cancel, a terminate, a restart, or simply after the standby stopped receiving) is, by section 3, unconfirmed: no reply said "done", no receipt, no effect. The rejoin: (a) the boot rule keeps the old primary from starting PostgreSQL; (b) its WAL from the divergence to its end is copied aside (to a directory on that server, covered by restic) with a `pg_waldump` list of the transactions in it, for the owner to read; nothing is replayed; (c) `pg_rewind` against the new primary. What `pg_rewind` does [D]: "Relation files are now in a state equivalent to the moment of the last completed checkpoint prior to the point at which the WAL timelines of the source and target diverged plus the current state on the source of any blocks changed on the target after that divergence", so the extra commits are overwritten. It "requires that the target server either has the `wal_log_hints` option enabled ... or data checksums enabled" (P1 sets `wal_log_hints`); the target must be shut down cleanly, and by default pg_rewind first runs crash recovery in single-user mode if it is not; WAL back to the divergence must be in `pg_wal` or fetched with `-c` through `restore_command`. "If pg_rewind fails while processing ... taking a new fresh backup is recommended": the fallback is a fresh base backup. Then (d) it starts as a standby with a recovery configuration written after the rewind (pg_rewind copies configuration files from the source [D]), and the new primary makes a slot for it; when it has caught up, the new primary goes to paired (N+2). **What is lost:** the unconfirmed commits, which no one was told succeeded; and what a person was only shown on the old primary. The old timeline's WAL that the old primary archived before it was cut off stays in the archive (no data deleted); a restore follows the newest timeline (whether pgBackRest's restore does so by default is **unverified**).

**The boot rule.** On any server, before PostgreSQL starts, a boot unit reads the newest valid record from S3 or from the other server's reader. If it names this server, PostgreSQL starts as primary; crash recovery may then make commits visible that the standby never got [M], and they stay unconfirmed until the standby streams them (their WAL is local, so it will) or until this server wins the alone record. If it names the other server, PostgreSQL is not started at all: the rejoin of step 6 runs instead, because a server that has diverged cannot simply follow the new primary. If no record can be read, PostgreSQL is not started. This replaces revision 8's lease.

**A failed step** stops the sequence; `promote --resume` continues from its own record and never takes N+2. Nothing promotes by itself.

**Tape heads and segments on the survivor.** For each computer the survivor compares the head (PostgreSQL) with the segments TF delivered. A head whose segment is missing refuses that computer until its tail is restored from S3 (B2): fail-closed for that computer only.

**The doors.** The tape append and the gateway refuse an epoch below the placement row [V] `internal/platform/computer_events.go:278-292`, `internal/gateway/placement_fence.go`; after a restore from S3, the epochs in the records are applied to the placement rows before any service starts, and the equality rule stays in U1. Mail has no fence of its own [V]; after P2b it writes through PostgreSQL and is fenced there.

## 5. The witness and the DNS flip

**Today.** C1 is defined, not installed [V] `docs/reference/WITNESS.md`. Its instance's cloud role has no policies (owner act, 2026-12-08); it stays without AWS access.

**What the flip is.** Availability, not safety. A server that is not the current writer cannot confirm a write (section 3), so the worst a wrong flip does is send people to a server that cannot confirm anything, or that does not run home's services at all; it may show them rows that will not survive (section 10). The owner can always set the record by hand.

**What W-DNS adds.**
- **A reader of both servers' health routes** over HTTPS: their record chains, root sets and attestations; a verifier with the root's public key and the certified keys; the high-water mark.
- **A map from server id to address**, a file the operator puts on the machine, never in the repository.
- **The flip rule.** It points the name at server X only when: the newest valid record it has seen from either server is N+1 naming X; X's own attestation is at N+1, signed within the last 2 minutes by the witness's clock, names N+1 as the newest record X read from S3, and reports a replay LSN at promotion at least the record's minimum; and no attestation or record from the other server is higher. It never flips without a record or on health alone, and it logs every refusal with its reason.
- **A Cloudflare token for one dedicated zone** holding only the two server records; the public name points into it (a CNAME, flattened at the apex: unverified). Creating the zone and the token are owner acts.
- **What a taken-over witness can do:** set that zone's records to any address. The mitigation is a CAA record with `accounturi` bound to our ACME account, kept where the witness's token cannot edit it, so another operator cannot get a certificate for the name; whether CAA is checked through the CNAME at a record outside the witness's zone is unverified. Q3.
- **Egress** to the two servers and Cloudflare's API; still only port 22 inbound.

## 6. Drills (D6)

Synthetic first: a throwaway primary and standby with synthetic load and a scratch stanza (the P1 note's restore drill is the first piece). Cuts: a hard kill of the primary; a lost primary disk; the primary partitioned from the standby but not from S3 (it must win alone, and the owner's promote must then be refused); the primary partitioned from both (it must pause, and acknowledge nothing after the promotion record); a restart of an isolated old primary (the boot rule must keep it from starting); a cancelled, a terminated and a crash-interrupted commit wait (the coordinator's PostgreSQL 17.11 test is the first piece: in each, the row becomes visible locally and the confirmation must still refuse, and after the rejoin the row must be gone from the old primary and absent on the new one). The loss is counted against a log of confirmations kept outside the cut; a confirmed write missing after a failover fails the drill. Then a promotion with record, attestation and a flip against a test name. Then the drill account, planned. **No real server is cut until the owner names a night.**

## 7. What "home" still means

Home is where PostgreSQL's primary, the home services and the tape segments are. P1, P2 and TF make the data survive its loss; station H makes the services run on Node A against the promoted standby. Until H, losing Node B stops every tape append, model call, publish and mail.

## 8. Keys, cold storage, the fork rule

Both servers hold the one tape key [V] `internal/selfdev/credentials.go:836-847`, unchanged. The writer keys and the owner's key are certified by the offline root. The restic password stays on both servers (D5a). The old nightly repository is deleted only after the first proved restore from S3, by an owner-confirmed act (D7). One realization writes at a time; a lost hand-off returns as a fork.

## 9. Open questions for the owner (each with the default the design follows)

- **Q1.** Synchronous commit and the confirmation for **every** write of the home services, not only spend, mail sends and owner acts (D2's ruling). It is the fence. **Default: every write**, confirmed after P1 measures the round trip, the confirmation wait and the commit latency under load. The alternative (D2 as ruled) leaves ordinary writes on an isolated old primary acknowledged and later discarded, for as long as people reach it; three rounds produced no fence outside PostgreSQL that holds.
- **Q2.** While home is alone (standby lost), it runs on one copy until the standby returns. **Default: automatic**, by the alone record; the alternative is that home pauses until the owner acts.
- **Q3.** A taken-over witness can repoint the dedicated zone. **Default: accept, with the CAA mitigation**, and the owner keeps hand control of the record.
- **Q4.** Both servers read S3 and hold the archive's key, against D5b's "write-only for servers". **Default: accept, as for restic under D5a, until organisations.**

## 10. What this design does not do

- Nothing promotes by itself; the witness flips only on a record and the named server's fresh attestation, and a wrong flip is an outage.
- A failover loses no confirmed write; it may surface an act whose confirmation was lost, and send its effect at least once.
- On an isolated old primary, rows can become visible that the standby never got (a cancel, a terminate, a restart [M]); they are discarded at rejoin, and a person may have been shown them there. Nothing that acts was allowed to act on them.
- Home pauses when it loses its standby until it wins the alone record, and indefinitely if it cannot reach S3 too.
- A promotion from an alone record is refused; then the choice is to wait for home or restore from S3.
- The home services do not run on Node A until H.
- Nothing here is built except what P1's lane builds.

## 11. The stations

| Station | Scope | Class, review |
| --- | --- | --- |
| **P1 (lane `pg-standby`)** | as its note. This design also needs of it: `wal_log_hints=on` (or checksums); `archive_mode=on` on both servers; the round trip, the confirmation wait and commit latency under load, the lag and the archive position measured on the real servers (D1, Q1); the first point-in-time restore from S3 (gates D7). `synchronous_standby_names` and the cluster's synchronous commit are set by U1, not P1, so that P1 ships without the fence's pause behaviour | red, two seats |
| **P2** | **P2a** auth's schema and store on PostgreSQL and every opener of section 1; **P2b** mail's routing and per-owner tables and the attachments, after reading inbound attachment storage and size; **P2c** for each: a forward copy, a reverse copy (PostgreSQL to SQLite) proved before any cutover, a parity check of every table, and a cutover in the order stop writes, final copy, parity, switch, in a window the owner names; rollback within the window by the reverse copy; **P2d** the outbox with claim-then-send on a confirmed claim, act ids, the spend file as a row. Protected surfaces: auth and session, sign-in and mail data, gateway spend. **No data deleted; the SQLite files stay read-only until a proved cutover; their removal is a later owner-confirmed act** | red, two seats each |
| **TF** | the tape segments and the deletion ledger copied near-continuously to the standby's server; the ledger's and revocations' S3 objects; the head/segment rule; its lag measured | red (tape and evidence), two seats |
| **U1** | the epoch record, the arbiter, the readers, the boot rule, the alone and paired transitions, synchronous commit on, **the confirmation function and every acknowledging path through it** (auth, maild, the proxy, the gateway, corpusd's append and receipt), the promote command with the LSN rule, the rejoin with the WAL set aside, the attestation, the equality rule | red, two seats |
| **W-DNS** | section 5, after C1 is installed and its record read; the owner creates the zone, the token and the CAA record | red (deploy routing), two seats |
| C1 | install the witness (D4: now); no receiver (D9) | as the mission |
| H | the home services startable on Node A against the promoted standby | red, two seats |
| B1, B2, B3 | restic on both servers; snapshots, tape tail and the nightly backup to S3; the restore drill | as the mission |
| U2 | section 6's drill on the drill account, after P1, P2, TF, H and U1 | red |
| N1, R1, T1 | as the mission | as the mission |
| ~~S0, E1~~ | retired with Litestream | |

### For the mission file

1. Add P1 (distinct from the mission's later person's-machine P1, which needs a new name), P2, TF and W-DNS; delete E1 and the Litestream parts of U1 and U2.
2. D1 to D9 take the rulings of 2026-12-08 ~23:00Z; C1 drops the receiver and gains W-DNS; Q1 is the owner's widening of D2.
3. `must_preserve`: keep "nothing promotes by itself"; add "nothing acts on a write the synchronous standby has not confirmed, except under an alone record won in S3" and "the witness changes DNS only on a verified record and the named server's fresh attestation".
4. The conjecture's `delta_o` measures the round trip, the commit latency, the pause on losing the standby, TF's lag and the archive position on the real servers.
