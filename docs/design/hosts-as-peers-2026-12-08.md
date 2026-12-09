# Hosts as peers: two servers, a PostgreSQL standby, a witness and object storage (2026-12-08)

Standing: undecided | kind: wanted | settled-by: the owner's verdict on the open questions of section 9 and the deployed proofs of stations P1, P2, TF, U1 and W-DNS of docs/definitions/choir-durable-hosts-2026-12-08.md

Revision 9. It applies the owner's rulings of 2026-12-08, about 23:00Z (D1 to D9, recorded in [the direction](owner-direction-three-hosts-and-a-minimal-home-2026-12-08.md) by the lead), and answers seat 2's review of revision 8 (section 0b). **This is the third round on the fence, so the frame is changed rather than patched:** revisions 7 and 8 fenced the old primary from outside PostgreSQL (a start check, then a systemd lease) and each review found a way around it. Revision 9 puts the fence inside PostgreSQL: an acknowledged write needs the standby's acknowledgement, and the only way to stop needing it is to win the next epoch by an S3 conditional write. There is no lease and no clock in the fence. Station P1 is built in lane `pg-standby` to its own note, `docs/design/postgres-standby-and-wal-archive-2026-12-08.md` (the P1 note). Earlier revisions and their dispositions are in git. Revision 9 has not been reviewed.

**[V]** read in the code at origin/main. **[H]** read on home by the lead or the coordinator, 2026-12-08. **[D]** read in PostgreSQL 17's documentation, section 26.2.8, fetched 2026-12-08. **Unverified** means not checked; where I state PostgreSQL's internals from memory of its source I mark it so.

## 0. The delta from revision 6.1 (revision 7; revision 9 widens the synchronous row to every write, Q1)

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


## 0b. Seat 2 on revision 8, and what changed

| # | Finding | Disposition | Where |
| --- | --- | --- | --- |
| B1 | The lease can be renewed from a stale peer cache; both servers can hold it | **Dissolved by the change of frame.** There is no lease. Renewal of the right to acknowledge is the standby's own acknowledgement of each commit, which a promoted standby no longer gives | 3, 4 |
| B2 | `BindsTo` does not stop PostgreSQL within L; a hung unit, a slow stop, a reboot or a suspended clock keep the old primary serving | **Dissolved.** Nothing depends on a unit stopping or on time. An old primary that keeps running cannot acknowledge a write, because its synchronous standby is gone and it cannot win the next epoch. A reboot is met by the boot rule: PostgreSQL starts as primary only if the newest record names its server | 4 |
| B3 | The outbox releases on `flush_lsn`: a flushed, unacknowledged commit releases an effect; the survivor never releases unreleased rows; `pg_current_wal_insert_lsn()` is not the commit LSN | **Accepted; the rule is replaced.** The sender **claims** a row in its own transaction, and sends only after that claim's commit returns (so the claim is on the standby). On the survivor, a claimed and unsent row is sent with the same key, and an unclaimed row is claimed: **at-least-once, deduplicated by the act's key**. An act whose commit reached the standby counts as done even if its acknowledgement was lost; the person sees it in their history. No LSN is recorded with a row | 3 |
| B4 | The minimum-LSN gate uses the archive end, not what the standby received | **Accepted.** Before `pg_promote` the standby's receiver is stopped and the command requires `pg_last_wal_replay_lsn() >= pg_last_wal_receive_lsn()`, and at least the archive's end. Under section 3 every acknowledged commit is in what the standby received | 4 |
| B5 | The witness can flip to an older N+1 or a lagging server | **Accepted, and demoted.** The flip now needs a fresh attestation (signed within 2 minutes of the witness's clock) naming the newest record the server itself has read from S3, its replay LSN at promotion compared with the record's minimum, and no higher record from the other server. More important: a wrong flip is now an outage, not a second writer, because a server that is not the current writer cannot acknowledge (section 3) | 5 |
| B6 | Deletions and revocations lose their cold path; a both-lost restore resurrects them | **Accepted.** Each ledger line and each revocation is also written to S3 as its own object, created only if absent, in the Object Lock bucket (`deletion/`, `revoke/`); a restore from S3 applies them before serving (revision 6's objects, for the cold path only) | 3, 11 |
| B7 | A taken-over witness can point the name anywhere in the zone | **Accepted as true.** A zone-scoped token cannot bound the address. Mitigation: a CAA record bound to our ACME account (RFC 8657 `accounturi`) set where the witness's token cannot edit it, so no certificate can be issued to another address's operator; whether CAA lookup through the CNAME reaches a record outside the witness's zone is **unverified**. The residual is Q3 | 5, 9 |
| N1 | S3 outage plus an unreachable peer stops a healthy home | **Changed and stated.** Home now pauses only if it loses the standby **and** cannot reach S3 to win the next epoch alone | 4 |
| N2 | No manual DNS fallback | **Accepted.** The owner can always set the record by hand; the witness's flip is a convenience on top | 5 |
| N3 | Placement epochs bumped after promotion | **Accepted as harmless now**: the old primary cannot acknowledge, so the bump orders computers, it does not fence the database | 4 |
| N4 | CNAME flattening at the apex unverified | **Accepted**, still unverified | 5 |

## The recommendation

- **Two servers run computers, configured alike.** Node B is home: PostgreSQL's primary and the home services. Node A carries the standby.
- **The fence is in PostgreSQL.** Every write of the home services is acknowledged only once the standby has it (section 3). An isolated old primary can commit locally but can acknowledge nothing.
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
| Node B (home) | PostgreSQL primary; home services; tape segments; its writer key, certified by the root | acknowledge a write its standby has not flushed, unless it holds an "alone" record |
| Node A | the standby (P1); computers; its writer key | write PostgreSQL while a standby; start PostgreSQL as primary unless the newest record names it |
| S3 | restic; pgBackRest's encrypted backups and archive; `epoch/`, `deletion/`, `revoke/` (in the Object Lock bucket once the owner creates it; until then in the main bucket under a deny of delete, delete-version and lifecycle changes) | be reached by the witness |
| Owner's machine | the owner's key; the promote command | — |
| The witness | prober, append-only record, public keys, high-water mark, a map of server id to address, a Cloudflare token for one dedicated zone | hold data, a signing key or any AWS access |

**S3 access.** Both servers read and write S3 with B1's credential: pgBackRest reads (the standby's `archive-get`, `info`, retention) and so does the epoch reader. Both hold the archive's cipher key, since the survivor must decrypt (P1 note). D5b's "write-only for servers" is not met literally: Q4.

## 3. The fence: every acknowledged write is on the standby

**The setting.** `synchronous_standby_names` names the standby and `synchronous_commit=on` for every write of the home services (cluster default), not only for spend, mail sends and owner acts. This widens D2's per-transaction rule to all writes; Q1 asks the owner, because it is the owner's ruling that is widened. Why: of the fences examined in three rounds, it is the only one that needs no clock, no lease and no unit to stop.

**What PostgreSQL gives [D].** "The application will not receive explicit acknowledgment of the successful commit of a transaction until the WAL data is known to be safely received by all the synchronous standbys." With the standby gone, waiting commits "may never be completed"; the remedy is to change `synchronous_standby_names` and reload. If the primary restarts while commits wait, "those waiting transactions will be marked fully committed once the primary database recovers". From PostgreSQL's source, not re-read (**unverified**): a waiting transaction stays invisible to other sessions until the wait ends; a cancelled or terminated wait ends it with a warning that the transaction "has already committed locally", after which it is visible. So our code sets no statement timeout on writes and never cancels a commit wait; a caller's deadline abandons the request, not the backend.

**Why it fences.** A promoted standby stops receiving from the old primary. From then on the old primary can commit locally but never be acknowledged, and it cannot drop the requirement, because dropping it needs an "alone" record (section 4), which it cannot win once the promotion record exists. Its unacknowledged local commits are set aside at rejoin. A restart of the old primary does not help it: the boot rule (section 4) refuses to start it as primary.

**The cost.**
- Every write waits for one round trip to Node A. **The round trip and the commit latency under load are unmeasured**; P1 measures them, and if they are too slow for the tape append the owner is asked again (Q1).
- When the standby is lost, home's writes pause until home wins the "alone" record: the time to detect the loss (`wal_sender_timeout`, default 60 s, or P1's check) plus one S3 write. Home pauses for longer only if it cannot reach S3 either.

**The outbox (B3).** An outward effect (a mail send; later a paid model call or a publish to a site) is a row written in the act's transaction, with an idempotency key from the act (owner, kind, act id), not from a regenerated body. The sender claims a row in its own transaction and sends only after that commit returns. On a promoted survivor the sender sends every claimed, unsent row with the same key and claims every unclaimed one. Effects are **at least once, deduplicated by the provider on the act's key**. Mail already sends a key [V] `internal/maild/resend.go:183-187`, and the digest a deterministic one [V] `internal/maild/digest.go:87-90`; how long the provider keeps keys is unverified. An act committed on the standby whose acknowledgement was lost is done: the person sees it in their history. If the person retries it under a new act id, it can happen twice; act ids made by the client, where a client exists, remove that (P2d).

**The cold path (B6).** A restore from S3 when both servers are lost loses what was not archived (`archive_timeout=300`). Account deletions and revocations must not come back from that: each deletion-ledger line and each revocation (a session, an API key, a passkey removal) is also written as its own object under `deletion/` or `revoke/` in the Object Lock bucket, created only if absent, after the act commits. A restore from S3 lists them (with versions; a delete marker or a gap is "unknown: refuse and tell the owner") and applies them before serving. After a restore from S3, **mail and spending wait for the owner** (D2).

**The loss, in one table.**

| | Failover to the standby | Restore from S3 (both lost) |
| --- | --- | --- |
| An acknowledged write | present | lost if not archived |
| A write committed but not acknowledged | present if the standby received it; otherwise set aside | as archived |
| Outward effects | at least once, by the act's key | mail and spending wait for the owner |
| Deletions and revocations | present (acknowledged) | re-applied from their S3 objects |
| Tape segments | as TF left them; the rule of section 4 | restic's cadence |

D1: the round trip, the pause on losing the standby, TF's lag and the archive position are accepted once measured on the real servers; no gate.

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
6. **Rejoin.** The old primary, whenever it comes back, finds N+1 by the boot rule and starts as a standby: `pg_rewind` against the new primary (needs `wal_log_hints=on` or data checksums, which P1 sets, and a stopped target, which the boot rule gives), else a fresh base backup; the new primary makes a slot for it. Its tail past the divergence is set aside, never replayed. When it has caught up, the new primary goes to paired (N+2).

**The boot rule.** On any server, PostgreSQL starts as primary only if the newest valid record it can read names its server; if the record names the other server it starts as a standby; if it cannot read S3 and the other server's reader, it does not start. This replaces revision 8's lease.

**A failed step** stops the sequence; `promote --resume` continues from its own record and never takes N+2. Nothing promotes by itself.

**Tape heads and segments on the survivor.** For each computer the survivor compares the head (PostgreSQL) with the segments TF delivered. A head whose segment is missing refuses that computer until its tail is restored from S3 (B2): fail-closed for that computer only.

**The doors.** The tape append and the gateway refuse an epoch below the placement row [V] `internal/platform/computer_events.go:278-292`, `internal/gateway/placement_fence.go`; after a restore from S3, the epochs in the records are applied to the placement rows before any service starts, and the equality rule stays in U1. Mail has no fence of its own [V]; after P2b it writes through PostgreSQL and is fenced there.

## 5. The witness and the DNS flip

**Today.** C1 is defined, not installed [V] `docs/reference/WITNESS.md`. Its instance's cloud role has no policies (owner act, 2026-12-08); it stays without AWS access.

**What the flip is.** Availability, not safety. A server that is not the current writer cannot acknowledge a write (section 3), so the worst a wrong flip does is send people to a server that refuses them. The owner can always set the record by hand.

**What W-DNS adds.**
- **A reader of both servers' health routes** over HTTPS: their record chains, root sets and attestations; a verifier with the root's public key and the certified keys; the high-water mark.
- **A map from server id to address**, a file the operator puts on the machine, never in the repository.
- **The flip rule.** It points the name at server X only when: the newest valid record it has seen from either server is N+1 naming X; X's own attestation is at N+1, signed within the last 2 minutes by the witness's clock, names N+1 as the newest record X read from S3, and reports a replay LSN at promotion at least the record's minimum; and no attestation or record from the other server is higher. It never flips without a record or on health alone, and it logs every refusal with its reason.
- **A Cloudflare token for one dedicated zone** holding only the two server records; the public name points into it (a CNAME, flattened at the apex: unverified). Creating the zone and the token are owner acts.
- **What a taken-over witness can do:** set that zone's records to any address. The mitigation is a CAA record with `accounturi` bound to our ACME account, kept where the witness's token cannot edit it, so another operator cannot get a certificate for the name; whether CAA is checked through the CNAME at a record outside the witness's zone is unverified. Q3.
- **Egress** to the two servers and Cloudflare's API; still only port 22 inbound.

## 6. Drills (D6)

Synthetic first: a throwaway primary and standby with synthetic load and a scratch stanza (the P1 note's restore drill is the first piece). Cuts: a hard kill of the primary; a lost primary disk; the primary partitioned from the standby but not from S3 (it must win alone, and the owner's promote must then be refused); the primary partitioned from both (it must pause, and acknowledge nothing after the promotion record); a restart of an isolated old primary (the boot rule must keep it a non-primary); a cancelled commit wait. The loss is counted against an acknowledgement log outside the cut. Then a promotion with record, attestation and a flip against a test name. Then the drill account, planned. **No real server is cut until the owner names a night.**

## 7. What "home" still means

Home is where PostgreSQL's primary, the home services and the tape segments are. P1, P2 and TF make the data survive its loss; station H makes the services run on Node A against the promoted standby. Until H, losing Node B stops every tape append, model call, publish and mail.

## 8. Keys, cold storage, the fork rule

Both servers hold the one tape key [V] `internal/selfdev/credentials.go:836-847`, unchanged. The writer keys and the owner's key are certified by the offline root. The restic password stays on both servers (D5a). The old nightly repository is deleted only after the first proved restore from S3, by an owner-confirmed act (D7). One realization writes at a time; a lost hand-off returns as a fork.

## 9. Open questions for the owner (each with the default the design follows)

- **Q1.** Synchronous commit for **every** write of the home services, not only spend, mail sends and owner acts (D2's ruling). It is the fence. **Default: every write**, confirmed after P1 measures the round trip and the commit latency under load. The alternative (D2 as ruled) needs a fence outside PostgreSQL, and three rounds have not produced one that holds: under it, an isolated old primary acknowledges ordinary writes that are later lost, for as long as people reach it.
- **Q2.** While home is alone (standby lost), it runs on one copy until the standby returns. **Default: automatic**, by the alone record; the alternative is that home pauses until the owner acts.
- **Q3.** A taken-over witness can repoint the dedicated zone. **Default: accept, with the CAA mitigation**, and the owner keeps hand control of the record.
- **Q4.** Both servers read S3 and hold the archive's key, against D5b's "write-only for servers". **Default: accept, as for restic under D5a, until organisations.**

## 10. What this design does not do

- Nothing promotes by itself; the witness flips only on a record and the named server's fresh attestation, and a wrong flip is an outage.
- A failover loses no acknowledged write; it may surface an act whose acknowledgement was lost, and send its effect at least once.
- Home pauses when it loses its standby until it wins the alone record, and indefinitely if it cannot reach S3 too.
- A promotion from an alone record is refused; then the choice is to wait for home or restore from S3.
- The home services do not run on Node A until H.
- Nothing here is built except what P1's lane builds.

## 11. The stations

| Station | Scope | Class, review |
| --- | --- | --- |
| **P1 (lane `pg-standby`)** | as its note. This design also needs of it: `wal_log_hints=on` (or checksums); `archive_mode=on` on both servers; the round trip and commit latency under load, the lag and the archive position measured on the real servers (D1, Q1); the first point-in-time restore from S3 (gates D7). `synchronous_standby_names` and the cluster's synchronous commit are set by U1, not P1, so that P1 ships without the fence's pause behaviour | red, two seats |
| **P2** | **P2a** auth's schema and store on PostgreSQL and every opener of section 1; **P2b** mail's routing and per-owner tables and the attachments, after reading inbound attachment storage and size; **P2c** for each: a forward copy, a reverse copy (PostgreSQL to SQLite) proved before any cutover, a parity check of every table, and a cutover in the order stop writes, final copy, parity, switch, in a window the owner names; rollback within the window by the reverse copy; **P2d** the outbox with claim-then-send, act ids, the spend file as a row. Protected surfaces: auth and session, sign-in and mail data, gateway spend. **No data deleted; the SQLite files stay read-only until a proved cutover; their removal is a later owner-confirmed act** | red, two seats each |
| **TF** | the tape segments and the deletion ledger copied near-continuously to the standby's server; the ledger's and revocations' S3 objects; the head/segment rule; its lag measured | red (tape and evidence), two seats |
| **U1** | the epoch record, the arbiter, the readers, the boot rule, the alone and paired transitions, synchronous commit on, the promote command with the LSN rule, the attestation, the equality rule | red, two seats |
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
3. `must_preserve`: keep "nothing promotes by itself"; add "no write is acknowledged that the standby has not flushed, except under an alone record won in S3" and "the witness changes DNS only on a verified record and the named server's fresh attestation".
4. The conjecture's `delta_o` measures the round trip, the commit latency, the pause on losing the standby, TF's lag and the archive position on the real servers.
