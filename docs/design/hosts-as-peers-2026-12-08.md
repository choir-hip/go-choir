# Hosts as peers: two servers, a PostgreSQL standby, a witness and object storage (2026-12-08)

Standing: undecided | kind: wanted | settled-by: the owner's verdict on the open questions of section 9 and the deployed proofs of stations P1, P2, TF, U1 and W-DNS of docs/definitions/choir-durable-hosts-2026-12-08.md

Revision 8. It applies the owner's rulings of 2026-12-08, about 23:00Z (D1 to D9, recorded in [the direction](owner-direction-three-hosts-and-a-minimal-home-2026-12-08.md) by the lead), and answers both seats' review of revision 7 (section 0b). Station P1 is built in lane `pg-standby` to its own note, `docs/design/postgres-standby-and-wal-archive-2026-12-08.md` (the P1 note); where this design needs something of P1 it says so in section 11. Earlier revisions are in git. Revision 8 has not been reviewed.

**[V]** means I read it in the code at origin/main. **[H]** means the lead or the coordinator read it on home on 2026-12-08 (read-only). **[D]** means I read it in PostgreSQL 17's documentation, "Log-Shipping Standby Servers", section 26.2.8 (fetched 2026-12-08). **Unverified** means I did not check it.

## 0. The delta from revision 6.1 (revision 7, unchanged in substance)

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

## 0b. Both seats on revision 7, and what changed

| # | Finding | Disposition | Where |
| --- | --- | --- | --- |
| S1-1 | **Blocking.** The fence does not stop a running old primary | **Accepted.** A lease: the primary serves only while it can confirm, from S3 or from the standby's server, that the newest record still names it; PostgreSQL and the home services are bound to the lease unit and stop when it lapses; the promoter waits out the lease before it promotes | 4 |
| S1-2 | **Blocking.** DNS can flip before promotion and fencing are done | **Accepted.** The witness flips only when the named server itself serves a signed "primary at N+1" attestation and reports it is out of recovery | 4, 5 |
| S1-3 | **Blocking.** A lagging standby can be promoted | **Accepted.** An LSN rule before `pg_promote` | 4 |
| S1 | `wal_log_hints` for `pg_rewind` | **Accepted.** P1 sets it (or data checksums); `pg_rewind` also needs a stopped target, which the lease gives | 4, 11 |
| S1 | The old primary's archiving must stop | **Accepted.** The lease stops its PostgreSQL; it rejoins in recovery, where it does not archive; the promoted server archives on the new timeline | 4, 11 |
| S1 | A replication slot | **Already in P1** (`choir_standby`); the promoted server makes one for the rejoining server | 4 |
| S1 | `auth.db` openers incomplete | **Accepted.** Listed in full | 1 |
| S1 | "Not carried by the standby" incomplete | **Accepted.** Listed in full; station TF added | 1, 11 |
| S1 | The P2 cutover is one-way | **Accepted.** P2c builds and proves a reverse copy before any cutover | 11 |
| F1 | **Blocking.** "A synchronous commit waits while the standby is gone" is false; a disconnect releases waiters | **Rejected on the mechanism, accepted on the claim.** PostgreSQL 17 [D] 26.2.8.4: such commits "may never be completed if any one of the synchronous standbys should crash"; the remedy it names is to change `synchronous_standby_names` and reload. And: "If primary restarts while commits are waiting for acknowledgment, those waiting transactions will be marked fully committed ... The guarantee we offer is that the application will not receive explicit acknowledgment of the successful commit ... until the WAL data is known to be safely received". So a commit can be **committed on the primary and not acknowledged**. Revision 7 overclaimed: the guarantee is for acknowledged acts only, and nothing may act on an unacknowledged row. The outbox releases by LSN, not by row visibility. A cancelled wait is not on that page; that it leaves the commit local is **unverified** and is treated like the restart case | 3 |
| F2 | **Blocking.** Servers do and do not read S3; no path for the owner's record to reach the servers | **Accepted.** The servers read S3: P1 as built reads it (`archive-get` as the standby's fallback, `pgbackrest info`, retention) with B1's credential, and the epoch readers need it. D5b's "write-only for servers" is therefore not met; Q4 asks. The owner's command writes the record to S3; each server's reader polls S3 and serves what it holds; the witness reads the servers | 2, 4, 9 |
| F3 | **Blocking.** A partitioned old primary serves at N indefinitely | **Accepted.** The lease (S1-1) | 4 |
| F4 | **Blocking.** The witness can flip to a standby or a server not holding N+1 | **Accepted.** The attestation (S1-2), and the witness never infers a server's role from the other server | 5 |
| F | Until P2, auth and mail are covered only by the nightly copy | **Accepted.** Stated as the interim | 1 |
| F | Tape segments: only a default, no station, no consistency rule | **Accepted.** Station TF and a head/segment rule | 1, 4, 11 |
| F | The deletion ledger: carried or not? | **Resolved.** It stays a file **by design**: it "lives outside auth.db and outside what the backup copies, so that after a restore ... the accounts that were deleted since can be found and deleted again" [V] `internal/accountpurge/runner.go:150-155`. Moving it into PostgreSQL would let a restore roll it back. Station TF copies it to the standby's server | 1, 11 |
| F | P2c has no stop-writes order | **Accepted.** Stop writes, final copy, parity, switch | 11 |
| F | `pg_rewind` preconditions | **Accepted** (with S1) | 4 |
| F | Inbound attachments and attachment size unread | **Accepted** as a precondition of P2b | 11 |
| F | A dedicated zone for the flipped name, unconditionally | **Accepted.** Q3 is withdrawn | 5 |

## The recommendation

- **Two servers run computers, configured alike.** Node B is home: PostgreSQL's primary and the home services. Node A carries the standby.
- **Every piece of durable product state on home is in PostgreSQL, or in a file station TF copies to the standby's server, or in restic.**
- **S3 holds the cold copy:** restic, and pgBackRest's encrypted base backups and WAL archive.
- **A promotion is a PostgreSQL promotion under a signed epoch and a lapsed lease.** Home's writer or the owner signs; nothing promotes by itself.
- **The witness follows.** It flips the public name only to a server that holds the newest record and says, signed, that it is primary under it.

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
| Node B (home) | PostgreSQL primary; home services; tape segments; its writer key, certified by the root; the lease unit | serve without a live lease |
| Node A | the standby (P1); computers; its writer key; the lease unit | write PostgreSQL while a standby; serve home services without a record naming it |
| S3 | restic; pgBackRest's encrypted backups and archive; `epoch/` (in the Object Lock bucket once the owner creates it; until then in the main bucket under a deny of delete, delete-version and lifecycle changes) | be written by the witness |
| Owner's machine | the owner's key; the promote command | — |
| The witness | prober, append-only record, public keys, the high-water mark, a map of server id to address, a Cloudflare token for one dedicated zone | hold data, a signing key, or any AWS access; flip on anything but section 5's rule |

**S3 access.** Both servers read and write S3 with B1's credential: pgBackRest needs to read (the standby's `restore_command` is `archive-get`; `info`; retention), and so do the epoch readers. The pgBackRest cipher key is on both servers, because the survivor must decrypt (P1 note). So a taken-over server can read the archive, as it can restic's (D5a). That does not meet D5b's "write-only for servers" literally: Q4.

## 3. Replication, the synchronous classes and the loss

**The mechanism.** PostgreSQL's physical streaming replication from Node B to Node A over the seam, slot `choir_standby`, and pgBackRest's archive (`archive_timeout=300`) and backups to S3 (P1 note).

**Synchronous only for three classes.** `synchronous_standby_names` names the standby; the cluster default becomes `synchronous_commit=local`; a transaction recording a spend, a mail send or an owner act sets `SET LOCAL synchronous_commit = on`. What PostgreSQL then guarantees [D]: **an acknowledged commit is on the standby**. What it does not: a commit whose wait is interrupted (the primary restarts; a cancel, unverified) can be committed on the primary and absent on the standby, with no acknowledgement given. And while the standby is gone, such commits wait without end [D].

Three rules follow:
1. **Nothing acts on an unacknowledged row.** A person is told "done" only on the commit's return. The outbox sender releases an effect only when the standby's flush position (`pg_stat_replication.flush_lsn`) has passed the commit's LSN, recorded with the row; it never releases by the row merely being visible.
2. **While the standby is gone, the three classes wait**, bounded by each caller's deadline; on the deadline the caller reports "held, not confirmed", and the row, if it committed locally, stays unreleased. The replication alarm (P1) mails. Taking the standby out of `synchronous_standby_names` so these acts proceed on one copy is an owner act, recorded; it is not automatic. This is the conservative default (Q1).
3. **After a promotion** a row committed on the old primary and never acknowledged is lost with the old primary's tail (set aside, section 4). No effect left for it, by rule 1.

**The outbox.** An outward effect is a row written in the same transaction as the act, with an idempotency key from the act (owner, kind, act id), not from a regenerated body. Mail already sends a key [V] `internal/maild/resend.go:183-187` and the digest a deterministic one [V] `internal/maild/digest.go:87-90`; the outbox replaces the body hash with the act's key. How long the provider keeps keys is unverified. After a promotion the survivor's sender resends unfinished, released rows with the same key.

**The loss.**

| | After a failover to the standby | After a restore from S3 (both lost) |
| --- | --- | --- |
| Acknowledged owner act, spend, mail send | present | lost if not archived; **mail and spending wait for the owner** (D2) |
| Unacknowledged act of those classes | may be lost; no effect was released | same |
| Everything else | the asynchronous lag at the loss, plus the old primary's writes until its lease lapsed (bounded by the lease, section 4) | what was not archived (`archive_timeout` 300 s bounds it) |
| Revocations, account-deletion intents | as "everything else" unless Q2 | same |
| Tape heads vs segments | heads in the lag; segments as TF left them; the rule of section 4 | restic's cadence |

D1: these are accepted once P1 and TF have measured them on the real servers; no gate.

## 4. The epoch record, the lease, promotion and the doors

**The record.** `{unit, N, writer server, the minimum LSN to promote from, issued at, the witness's last observation or "witness unreachable"}`, signed, all fields bound. The unit is home (PostgreSQL's primary and the home services move together). One object per N, `epoch/<unit>/<N zero-padded>`, created only if absent (S3 `If-None-Match: *`; unverified, U1 tests it).

**Who signs (D3).** A writer key on each server and the owner's key, each certified by the offline root. A record for N+1 is valid if signed by the owner's key, or by the writer key of the server that record N names. Home hands off in a planned move; the owner signs when home is lost; a standby cannot promote itself. A taken-over home can sign a hand-off anywhere: the cost D3 accepted. A versioned root set in the same prefix revokes keys; readers keep the highest root-set version seen.

**Readers.** Each server runs an epoch reader that polls S3 and serves the records it holds (the chain and the root set) on its health route. Every reader keeps the highest N it has seen and never lowers it; two valid records at one N, a lowered N or a delete marker over the newest object is "unknown: refuse and tell a person". A reader that has never seen a record refuses.

**The lease (the fence a running old primary cannot ignore).** A lease unit on each server renews every few seconds by confirming that the newest valid record names this server, from either of two sources: its own read of S3, or the other server's reader (which reads S3 itself). It does not renew if either source shows a newer record naming another server. If it has not renewed for L seconds (a monotonic clock), it stops: PostgreSQL's unit and the home services' units are bound to it (`BindsTo`), so the lease lapsing, or the lease unit dying, stops them. L is set by U1 (default 30 s). Cost, stated: a home that reaches neither S3 nor Node A for L stops itself. Its asynchronous writes in those L seconds are the bounded loss of section 3. A guest on that server can still write its own disk; it cannot append tape or call models once the home services stop.

**Promotion, in this order.**
1. **Sign and write record N+1** naming the survivor and the minimum LSN: in a planned move, home's final LSN after its writes stop; in an unplanned one, the end of the newest archived segment (pgBackRest `info`).
2. **Fence.** Planned: home's services and PostgreSQL stop by a step. Unplanned: the promote command waits **2L** after the record is readable in S3, so any old primary has seen N+1 or lapsed. A placement epoch is raised for each computer whose writer moves, by `BumpEpochFenced` [V] `internal/vmctl/placement_fence_push.go:26-35,138-150`, once the survivor's PostgreSQL is writable (step 3).
3. **Catch up and promote.** The standby replays everything it can reach, streaming or from the archive through `archive-get`; the command refuses unless its replay LSN is at least the record's minimum. Then `pg_promote`, the new timeline, archiving from the new primary (P1 must configure `archive_mode=on` on both servers; a server in recovery does not archive). The home services start and serve only after reading N+1 naming their server.
4. **Attest.** The survivor serves, signed by its writer key, `{unit, N+1, role primary, timeline, replay LSN at promotion}`, only once `pg_is_in_recovery()` is false and the services are up.
5. **DNS**, by the witness (section 5).
6. **Rejoin.** The old primary, stopped by its lease, comes back as a standby: `pg_rewind` against the new primary (needs `wal_log_hints=on` or data checksums, which P1 sets, and a stopped target, which the lease gives), else a fresh base backup; then the new primary makes a slot for it. Its tail past the divergence is set aside, never replayed.

A failed step stops the sequence fail-closed; `promote --resume` continues from its own record and never takes N+2. Nothing promotes by itself.

**Tape heads and segments on the survivor.** For each computer the survivor compares the head (from PostgreSQL) with the segments TF delivered. A head whose segment is missing refuses that computer until its tail is restored from S3 (B2): fail-closed for that computer, not for the server.

**The doors.** The tape append and the gateway already refuse an epoch below the placement row [V] `internal/platform/computer_events.go:278-292`, `internal/gateway/placement_fence.go`; the row is streamed, so a failover keeps it current. After a restore from S3, the higher epochs in the records are applied to the placement rows before any service starts, and the equality rule (admit only an epoch equal to the row's) stays in U1. Mail has no fence of its own [V]; after P2b it runs only where the home services run, so the lease fences it.

## 5. The witness and the DNS flip

**Today.** C1 is defined, not installed [V] `docs/reference/WITNESS.md`. Its instance's cloud role has no policies (owner act, 2026-12-08, reported by the interface); it stays without AWS access.

**What W-DNS adds.**
- **A reader of both servers' health routes** over HTTPS: their record chains, root sets and attestations. A server cannot forge a record; a withheld record is served by the other server; an older one is refused by the high-water mark.
- **A verifier** with the root's public key and the certified public keys.
- **A map from server id to address**, a file the operator puts on the machine, never in the repository.
- **The flip rule.** It points the name at server X only when: the newest valid record is N+1 naming X; **X itself** serves that record and its own signed attestation of being primary at N+1; and X answers the health probe. It never infers X's role from the other server. On any doubt it does nothing and records why. It never flips without a record or on health alone.
- **A Cloudflare token for one dedicated zone** that holds only the two server records; the public name points into that zone (a CNAME, flattened at the apex by Cloudflare: unverified). A taken-over witness can then move the name only between the two servers, and the server that does not hold the record does not serve home. Creating the zone and the token are owner acts.
- **Egress** to the two servers and Cloudflare's API; still only port 22 inbound.

## 6. Drills (D6)

Synthetic first: a throwaway primary and standby with synthetic load and a scratch stanza (the P1 note's restore drill is the first piece). Cuts: a hard kill of the primary, a lost primary disk, a partition of measured length (the lease must stop the primary within L), a cancelled synchronous wait. The loss is counted against an acknowledgement log outside the cut, for acknowledged and unacknowledged synchronous rows and asynchronous ones separately. Then a promotion with record, attestation and a flip against a test name. Then the drill account, planned. **No real server is cut until the owner names a night.**

## 7. What "home" still means

Home is where PostgreSQL's primary, the home services and the tape segments are. P1, P2 and TF make the data survive its loss; station H makes the services run on Node A against the promoted standby. Until H, losing Node B stops every tape append, model call, publish and mail.

## 8. Keys, cold storage, the fork rule

Both servers hold the one tape key [V] `internal/selfdev/credentials.go:836-847`, unchanged. The writer keys and the owner's key are certified by the offline root. The restic password stays on both servers (D5a). The old nightly repository is deleted only after the first proved restore from S3, by an owner-confirmed act (D7). One realization writes at a time; a lost hand-off returns as a fork.

## 9. Open questions for the owner (each with the default the design follows)

- **Q1.** While the standby is gone, spend, mail sends and owner acts wait (bounded per call, reported as held). **Default: they wait; continuing on one copy is an owner act each time.**
- **Q2.** Add revocations (sessions, API keys, passkey removals) and account-deletion intents to the synchronous classes? Rare acts; a rolled-back revocation is a security effect. **Default: yes.**
- **Q4.** P1 as built reads S3 from both servers and both hold the archive's cipher key, so a taken-over server can read sign-in and mail history from the archive once P2 lands. D5b chose "write-only for servers". **Default: accept, as for restic under D5a, until organisations; a write-only path would need the standby to stream only (no archive fallback) and restores by an owner-issued credential.**

(Q3 of revision 7 is withdrawn: the dedicated zone is the design.)

## 10. What this design does not do

- Nothing promotes by itself; the witness flips only on a record and the named server's own attestation.
- A failover loses the asynchronous lag and up to L seconds of an isolated primary's asynchronous writes; unacknowledged synchronous rows may be lost with no effect released.
- A home cut off from both S3 and Node A stops itself after L.
- The home services do not run on Node A until H.
- Nothing here is built except what P1's lane builds.

## 11. The stations

| Station | Scope | Class, review |
| --- | --- | --- |
| **P1 (lane `pg-standby`)** | as its note. This design also needs of it: `wal_log_hints=on` (or checksums); `archive_mode=on` on both servers so a promoted standby archives; the lag and archive position measured on the real servers (D1); the first point-in-time restore from S3 (gates D7) | red, two seats |
| **P2** | **P2a** auth's schema and store on PostgreSQL and every opener of section 1; **P2b** mail's routing and per-owner tables and the attachments, after reading inbound attachment storage and the attachments' size; **P2c** for each: a forward copy, a reverse copy (PostgreSQL to SQLite) proved before any cutover, a parity check of every table, and a cutover in that order: stop writes, final copy, parity, switch, in a window the owner names; rollback within the window by the reverse copy; **P2d** the outbox, the three synchronous classes, and the spend file as a row. Protected surfaces: auth and session, sign-in and mail data, gateway spend. **No data deleted; the SQLite files stay read-only until a proved cutover; their removal is a later owner-confirmed act** | red, two seats each |
| **TF (new)** | the tape segments and the deletion ledger copied near-continuously to the standby's server; the head/segment rule of section 4; its lag measured | red (tape and evidence), two seats |
| **U1** | the epoch record, its readers, the lease, the promote command of section 4 with the LSN rule, the attestation, the equality rule | red, two seats |
| **W-DNS (new)** | section 5, after C1 is installed and its record read; the owner creates the zone and the token | red (deploy routing), two seats |
| C1 | install the witness (D4: now); no receiver (D9) | as the mission |
| H | the home services startable on Node A against the promoted standby | red, two seats |
| B1, B2, B3 | restic on both servers; snapshots, tape tail and the nightly backup to S3; the restore drill | as the mission |
| U2 | section 6's drill on the drill account, after P1, P2, TF, H and U1 | red |
| N1, R1, T1 | as the mission | as the mission |
| ~~S0, E1~~ | retired with Litestream | |

### For the mission file

1. Add P1 (named in the P1 note as distinct from the mission's later person's-machine P1, which needs a new name), P2, TF and W-DNS; delete E1 and the Litestream parts of U1 and U2.
2. D1 to D9 take the rulings of 2026-12-08 ~23:00Z; C1 drops the receiver and gains W-DNS.
3. `must_preserve`: keep "nothing promotes by itself"; add "the witness changes DNS only on a verified record and the named server's own attestation" and "no effect is released for an unacknowledged synchronous act".
4. The conjecture's `delta_o` measures PostgreSQL's lag, the archive position, TF's lag and L on the real servers.
