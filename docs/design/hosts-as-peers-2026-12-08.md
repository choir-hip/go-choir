# Hosts as peers: two servers, a PostgreSQL standby, a witness and object storage (2026-12-08)

Standing: undecided | kind: wanted | settled-by: the owner's verdict on the open questions of section 9 and the deployed proofs of stations P1, P2 and W-DNS of docs/definitions/choir-durable-hosts-2026-12-08.md

Revision 7. It applies the owner's rulings of 2026-12-08, about 23:00Z, taken by interview (D1 to D9, recorded in [the direction](owner-direction-three-hosts-and-a-minimal-home-2026-12-08.md) by the lead). Revisions 4 to 6.1 and their three review rounds are in git; what the rulings retire is deleted here, not kept as history. Revision 7 has not been reviewed.

**[V]** means I read it in the code at origin/main in this lane. **[H]** means the lead or the coordinator read it on home on 2026-12-08 (read-only). **[M]** means measured (conditions given). **Unverified** means I did not check it. Estimates are in agent time.

## 0. The delta from revision 6.1

| What changes | Why (the ruling) |
| --- | --- |
| Sign-in (`auth.db`) and mail (the routing `mail.db` and one `mail.db` per user) move into PostgreSQL. The survivor has them through the streaming standby: no restore, no S3 read | D5b: "Move sign-in and mail into Postgres" |
| A PostgreSQL 17 streaming standby on Node A and a WAL archive to S3 (pgBackRest or WAL-G) are built now, in parallel: station P1 | D8: "Start now, in parallel"; D2's answer: streaming standby plus WAL archive |
| Litestream, the S0 synthetic-SQLite slice, the Litestream loss window, station E1 (the store's explicit checkpoints) and the rename-path work are retired. No SQLite file on home still needs them (section 2) | D5b; the rest follows from it |
| Per-transaction synchronous commit for spend, mail sends and owner acts only; everything else commits asynchronously to the standby. Outward effects go through an outbox with idempotency keys | D2's answer |
| "Mail and spending wait for the owner" applies only to a restore from S3 when both servers are lost. After a failover to the standby nothing waits | D2's reading; the S3 case keeps the default because the owner did not rule on it explicitly |
| The epoch record is signed by home's writer (the sign-in unit's writer) or by the owner; the root key is offline. Revision 5/6's "owner alone" is reversed | D3: "Home server and owner" |
| Promotion is: sign the epoch record, promote the standby, fence the old primary by the epoch, flip DNS. The old primary rejoins as a standby | D2's answer; D4 |
| The witness also flips DNS, automatically, on a verified record. It reads the record from both servers over HTTPS, verifies with public keys, holds no signing key, no data and no AWS access, and holds a Cloudflare credential for the one public name | D4: "Install and build auto-DNS now"; D9: "Watcher, no data" |
| The loss window is accepted once measured on the real servers; no gate is built | D1: "Accept, after measuring" |
| Drills: synthetic first, then the drill account; no real server is cut until the owner names a night | D6 |
| The old nightly repository on the other server is deleted only after the first proved S3 restore, and only by an owner-confirmed act | D7 |
| The restic password stays on both servers until organisations exist | D5a |
| New stations P1, P2 (its own sub-stations) and W-DNS; S0, E1 and the Litestream parts of U1 and U2 are deleted | all of the above |

## The recommendation

- **Two servers run computers, configured alike.** Node B is home: PostgreSQL's primary and the home services. Node A carries a PostgreSQL 17 streaming standby.
- **Every piece of durable product state on home is in PostgreSQL or in files restic covers.** Sign-in and mail join the cluster (P2), so one established replication mechanism covers them, the placements, the heads and receipts, the owner acts and the Autopaper object graph.
- **S3 holds the cold copy:** restic as today, plus PostgreSQL's base backups and continuous WAL archive for a point-in-time restore when both servers are lost.
- **A promotion is a PostgreSQL promotion under a signed epoch.** A person or home's writer signs; nothing promotes by itself.
- **The witness watches and follows.** It flips the public name only to the server a verified epoch record names.
- **Capacity is added when people use it.** No third server until then (owner).

## 1. Where the state is, and what carries it

**What PostgreSQL holds today [H]:** `control` about 30 GB and `graph` about 21 GB; `wal_level=replica`; `archive_mode=off`; no standby (`pg_stat_replication` empty); `synchronous_commit=on`, which with no standby named means a local flush.

**Sign-in today [V].** `internal/auth` opens one SQLite file with `modernc.org/sqlite` (`internal/auth/store.go:341-361`); there is **no PostgreSQL path** in `internal/auth` or `internal/maild` (no `pgx` or `lib/pq` import). It has 19 tables (users, credentials, refresh sessions, API keys, recovery tokens, challenge state, pending registrations and the waitlist, device authorisations, desktop exchange codes, e-mail sign-in attempts, account sets and members, the account deletion record, deletion challenges and receipts, owner root keys and their wraps). Its non-test code has 28 transaction sites and 122 `Exec` calls in 12,061 lines, and 8 SQLite-dialect constructs (`INSERT OR`, `PRAGMA`, `datetime(` and the like). The file is opened by more than the auth service: `cmd/auth` (also its deletion and restore-check tools), the proxy (`internal/proxy/handlers.go:440`), `cmd/demo-account`, vmctl's ownership, retention and account-deletion paths (`internal/vmctl/ownership.go:1283-1286`, `account_deletion.go:72-101`), and `internal/purgeguard` read-only (`purgeguard.go:103-111`). Each moves with it. Beside the file, an account-deletion ledger (`account-deletion-ledger.jsonl`) lives in the auth directory [V] `scripts/off-host-backup.sh:567`.

**Mail today [V].** A routing database (`internal/maild/store.go:241-242`) and one `mail.db` per owner created on demand (`store.go:283-311`), with 22 tables between them (aliases, receive policies, sender allow-list, webhook events, provider message and approval-token indexes, owner addresses, number sequence and alias receipts, digest subscriptions, runs and sends, migrations; per owner: messages, recipients, attachments, source packets, ingress events, drafts and their approval events, tokens, edit requests, risk alerts). 14 transaction sites, 66 `Exec` calls, 8,898 lines, 28 SQLite-dialect constructs. **Outbound attachments are files** under the mail directory (`internal/maild/attachments.go:215-230`); whether inbound ones are is unverified. Opened by `cmd/maild` and `cmd/maildctl`.

**The SQLite files on home, and where each goes** (inventory read on home [H]; per-user paths not named):

| File class | Size on home | What it is | Where it goes |
| --- | --- | --- | --- |
| `/var/lib/go-choir/auth/auth.db` | 2.0 MB | sign-in, sessions, keys, deletions | **PostgreSQL** (P2a). Old file kept read-only until a proved cutover |
| `/var/lib/go-choir/mail/mail.db` | 2.2 MB | mail routing, digest runs | **PostgreSQL** (P2b), same |
| `mail/users/<user>/mail.db` (one per user, 19 files) | 88 KB to 11 MB each | each owner's mailbox | **PostgreSQL** (P2b), one table set keyed by owner, same |
| mail attachment files (not SQLite) | unverified | outbound attachments | **PostgreSQL** with the mailbox (P2b); size read first |
| `offhost-backup/staging/sqlite/{auth,mail}.db` | 2.0 MB, 2.2 MB | the nightly `.backup` copies [V] `scripts/off-host-backup.sh:537-546` | **retired** with P2's cutover: `pg_dump` and the WAL archive carry the data; the staging step is removed then, not before |
| `gateway/search-health.db` | 44 KB | the search plane's provider health and backoff [V] `internal/gateway/searchplane/sqlite_health.go` | **keep as is, restic only.** It is a cache of provider health; a fresh one on the survivor relearns backoff. Not product data |
| `platform-artifacts/capture-fts/*.db` (34 files, one of 1.4 GB) | about 1.5 GB | the captured pages' full-text index | **cache, rebuilt**: excluded from the backup as "derived, rebuilt by corpusd's catch-up" [V] `scripts/off-host-backup.sh:220`. Whether a rebuild of 1.4 GB on the survivor is fast enough is unverified |
| `source-service/sourcecycled.db` | 18 MB | the retired source service's file | **keep as is, restic only.** No code on main opens it (`git grep`, my run). Deleting it is the owner's act |
| `/nix/var/nix/db/db.sqlite`, nix fetcher and binary caches (root's and host-build's) | 57 MB and below | the system's own | **system; rebuilt** from the flake. Not backed up as product state |
| codex `logs_1.sqlite`, `state_5.sqlite` | 4 KB | a tool's local state | **ignore** |
| searx `sxng_cache_*` under the unit's private tmp | under 100 KB | the search engine's cache | **cache, discarded** |

So once P2 has cut over, **no SQLite unit on home needs Litestream**. Computers' stores (`state.db` in guests) were the other Litestream candidate; they already have a recovery, the snapshot plus the tape tail (B2), and a second one is not built. Litestream, S0 and E1 are retired.

**What the standby does not carry.** Files: the tape segments are kept on disk on home and only the heads and receipts are in PostgreSQL [V] `docs/system-map.md` ("The host keeps tape segments on disk"); the gateway's day spend is a JSON file [V] `internal/gateway/paid_budget.go:122-139`; the mail attachments until P2b; the deletion ledger. After a failover the heads are current and the **segments are not**: a head without its segment is the exposure revision 6 named for the tape, now narrowed to the segment files. It needs the segments on the standby's server by a copy the size of the tape tail, or the segments in PostgreSQL; not decided here (section 9, Q2).

## 2. The parts

| Part | Holds | Must not |
| --- | --- | --- |
| Node B (home) | PostgreSQL primary; home services; the tape segments; its writer key, certified by the root | differ from Node A without a reason in the nix module |
| Node A | PostgreSQL 17 streaming standby (P1); computers; its writer key, certified by the root | write PostgreSQL while it is a standby |
| S3 | restic (as today); base backups and the WAL archive (P1); the epoch records (`epoch/`, in the Object Lock bucket once the owner creates it) | be read by a server: under D5b the servers write the archive and do not read it; a restore from S3 uses a credential the owner issues (whether WAL-G or pgBackRest can push without read access is **unverified**, P1 picks the one that can). restic keeps its read access (D5a) |
| The witness (C1, W-DNS) | the prober and its append-only record; public keys; the last epoch it applied; a Cloudflare token for the public name | hold data, a signing key, or any AWS access; flip DNS on anything but a verified record |

## 3. Replication and the loss it leaves

**The mechanism.** PostgreSQL's own physical streaming replication from Node B to a standby on Node A, a base backup and continuous WAL archive to S3 (pgBackRest or WAL-G; their fit for NixOS and PostgreSQL 17 is **unverified**, P1 decides). Established, covers both databases and everything P2 adds, nothing hand-built.

**Synchronous only where it matters.** The cluster names the standby in `synchronous_standby_names` and keeps `synchronous_commit=local` as its default. A transaction that records a spend, a mail send or an owner act sets `SET LOCAL synchronous_commit = on`, so it returns only when the standby has flushed it, and a promoted standby holds it. Everything else streams asynchronously. Three facts P1 must prove, from PostgreSQL's documents and a drill (I did not re-read them this session; **unverified**): a synchronous commit waits while the standby is gone; cancelling that wait leaves the transaction committed locally and not on the standby; the default is set per cluster and overridden per transaction as written. So a synchronous wait is bounded by a deadline, and on the deadline the act is **committed and held**: its outward effect stays in the outbox until the standby's flush position passes the commit, or the owner releases it.

**The outbox.** Every outward effect (a mail send; later a paid model call and a publish to a site) is a row written in the same transaction as the act that causes it, with an idempotency key derived from the act (owner, kind, the act's id), never from a regenerated body. A sender reads unsent rows, calls the provider with the key and marks the row sent. After a promotion the survivor's sender resends unfinished rows with the same key. Mail already sends a key [V] `internal/maild/resend.go:183-187` (a hash of the body) and the digest a deterministic one [V] `internal/maild/digest.go:87-90`; the outbox replaces the body hash with the act's key. How long the mail provider keeps a key is **unverified**. A publish of a revision already published returns the same version [V] `internal/platform/service.go:739-754`. The gateway has no idempotency key [V]; a paid model call lost in the window is accepted (the provider's usage is its record).

**The loss.** After a failover to the standby: nothing in the three synchronous classes; for the rest, the asynchronous lag at the moment of loss (**unmeasured**; P1 measures it on the real servers under real load). After a restore from S3 with both servers lost: whatever WAL had not been archived (bounded by the archive timeout P1 sets; **unmeasured**). D1: these are accepted once P1 has measured them on the real servers, with no gate; the owner is asked again if they are worse than the measured lag of a second or so.

**What follows for effects.**

| Effect | After a failover to the standby | After a restore from S3 (both lost) |
| --- | --- | --- |
| Owner act, spend, mail send | present (synchronous) | lost if not archived; **mail and spending wait for the owner** (D2's default for this case) |
| Mail delivered by the outbox | resent with the same key; the provider dedupes | as left |
| Revocation, account deletion | in the asynchronous lag (Q1 proposes adding them to the synchronous set) | lost if not archived; the owner is told |
| Sign-in, registration | in the lag; the person signs in again | same |
| Placement and epoch rows | in the lag; a promotion raises the epoch anyway (section 4) | a stale row is corrected from the epoch records before any service starts |
| Tape heads | in the lag | the archive's position |
| Tape segments | **not carried** (section 1; Q2) | restic's cadence |

The S3 revocation and deletion-intent objects of revision 6 answered Litestream's window of seconds on auth; under Q1's default they are deleted from the design.

## 4. The epoch record, promotion and the doors

**The record.** `{unit, N, writer server, issued at, the witness's last observation or "witness unreachable"}`, signed; the signature binds all of it. The unit is home: PostgreSQL's primary and the home services move together. One object per N, `epoch/<unit>/<N, zero-padded>`, created by a conditional write that succeeds only if absent (S3 `If-None-Match: *`; **unverified**, P1 or U1 tests it), in the Object Lock bucket the owner creates; until it exists, in the main bucket under a deny of delete, delete-version and lifecycle changes.

**Who signs (D3).** Two kinds of key, each certified by the root, which stays offline: **a writer key on each server**, and **the owner's key**. A record for N+1 is valid when signed by the owner's key, or by the writer key of the server that record N names as writer. So home's writer can hand off in a planned move, and the owner signs when home is lost; a standby cannot promote itself. A taken-over home can sign a hand-off to anywhere; that is the cost the owner accepted with D3. A root-set object, versioned in the same prefix, revokes a key; a reader keeps the highest root-set version it has seen and refuses a record whose signer it revokes.

**Reading it.** Every reader (the doors and the services at start read S3; the witness reads both servers, section 5) keeps the highest N it has seen per unit and never lowers it; a listing that shows less, two valid records at one N, or a delete marker over the newest object is read as "unknown: refuse and tell a person", never as absent. A reader that has never seen a record for the unit refuses.

**Promotion, in this order.**
1. **Sign and write the epoch record N+1** naming the survivor (home's writer for a planned move; the owner when home is lost). This is the fence: from here the doors refuse the old primary.
2. **Fence the old primary.** If it is reachable: stop its home services and PostgreSQL. Whether or not it is reachable, the home services refuse to start or serve unless the newest record names their server; on the old primary they find N+1 and stop. A placement epoch is raised for each computer whose writer moves, by `BumpEpochFenced` [V] `internal/vmctl/placement_fence_push.go:26-35,138-150`.
3. **Promote the standby** (`pg_promote`), then start the home services on the survivor; they serve only after reading N+1 naming their server.
4. **Flip DNS.** The witness sees N+1, verifies it, checks that the named server answers its health probe, and points the public name at it (section 5). The promote command does not touch DNS.
5. **The old primary rejoins as a standby**, by `pg_rewind` or a fresh base backup, never by merging its tail. Anything it committed after the last streamed position is set aside, not replayed.

If a step fails the sequence stops fail-closed and `promote --resume` continues from the record it already wrote (it recognises N+1 as its own by the signed content and does not take N+2). Nothing promotes by itself; the witness only follows a record.

**The doors.** The tape append and the gateway already refuse a presented epoch below the placement row [V] `internal/platform/computer_events.go:278-292`, `internal/gateway/placement_fence.go`; with the row streamed to the standby, a failover keeps it current, so revision 6's "restore rule" is needed only after a restore from S3: there, any higher epoch in the records is applied to the placement rows before a service starts. The equality rule (admit only a presented epoch equal to the row's) stays as U1 wrote it, for that case. Mail has no fence today [V] (no epoch in `internal/maild`); after P2b, maild runs only where the home services run, so the start check of step 2 fences it.

## 5. The witness and the DNS flip

**What it is today.** C1 is defined and not installed [V] `docs/reference/WITNESS.md`: a prober, an append-only hash-chained record, no Choir service, only port 22. The rented instance exists; its cloud role now has **no policies** (an owner act on 2026-12-08, reported by the interface; not read by me), so the witness has no AWS access, and the design keeps it that way.

**What W-DNS adds to C1.**
- **A reader of the epoch records, over HTTPS from both servers, not from S3.** Each server serves the records it holds (the chain of `epoch/<unit>/<N>` and the root set) on its public health route. The witness asks both and takes the highest record that verifies. A server cannot forge a record (it is signed); a server that withholds the newest one is outvoted by the other, which serves it; a server that shows an older one is refused by the high-water mark. Two valid records at one N is a refusal. So S3 read access is not needed. The case it does not cover: both servers withhold N+1, which means no server is serving under it, and then there is nothing to flip to.
- **A verifier** with the root's public key and the certified public keys, the high-water mark of section 4 persisted on its disk, and the rule of section 4 for a valid signer.
- **A map from server id to address**, a file the operator puts on the machine (never in the repository), so a record can only point the name at one of the two known servers, never at an address the record carries.
- **A flipper.** On a newer verified record whose server answers the probe, it sets the public name's record at Cloudflare to that server and appends what it did to the witness record. It refuses, and records why, on any doubt (two records at one N, an unknown or revoked signer, a lowered N, a server that does not answer, a Cloudflare error). It never flips without a record and never on health alone.
- **The Cloudflare credential**, a file under `/var/lib/choir-witness/` readable by the flipper's user only. It is meant to be scoped to the one DNS record. **Whether a Cloudflare API token can be scoped to one record rather than a whole zone is unverified**; if it cannot, the token is zone-scoped DNS-edit on the one zone, and a taken-over witness could change any record in that zone (Q3).
- **Egress** to the two servers' HTTPS and to Cloudflare's API; still only port 22 inbound.

What a taken-over witness can then do: point the name at the other known server (which refuses to serve without a record naming it), or, if the token is zone-wide, at anywhere in the zone; it can read the epoch records, which are not secret. It cannot sign, read data or reach S3.

## 6. Drills (D6)

Synthetic first: a throwaway PostgreSQL primary and standby with synthetic load and the archive to a throwaway S3 prefix; the cuts are a hard kill of the primary, a lost primary disk, and a partition of measured length; the loss is counted against an acknowledgement log kept outside the cut, for synchronous and asynchronous transactions separately; then a promotion with the record and a DNS flip against a test name. Then the drill account on the real servers, planned. **No real server is cut until the owner names a night.**

## 7. What "home" still means

Home is still where PostgreSQL's primary and the home services run, and where the tape segments are. P1 and P2 make the data survive the loss of home; station H (the home services startable on Node A against the promoted standby) makes the product's writes resume there. Until H lands, losing Node B still stops every tape append, model call, publish and mail, though nothing in PostgreSQL is lost beyond the lag.

## 8. Keys, cold storage, the fork rule

Both servers hold the one tape key [V] `internal/selfdev/credentials.go:836-847`; unchanged. Each server's writer key and the owner's key are certified by the offline root (section 4). The restic password stays on both servers until organisations exist (D5a). The old nightly repository on the other server is deleted only after the first proved restore from S3, and then only by an owner-confirmed act (D7). The fork rule and a person's own machine are as in revision 6: one realization writes at a time, a lost hand-off returns as a fork.

## 9. Open questions for the owner (each has a default the design follows)

- **Q1.** Add revocations (sessions, API keys, passkey removals) and account-deletion intents to the synchronous set? They are rare and a rolled-back revocation is a security effect. **Default: yes**; the S3 revocation and deletion objects of revision 6 are not built.
- **Q2.** The tape segments are files on home and the standby does not carry them. **Default: a station copies each computer's segments to the standby's server continuously (the tape tail), before H**; the alternative, segments into PostgreSQL, is larger.
- **Q3.** If Cloudflare cannot scope a token to one record: **default: put the public name in a zone of its own (or a delegated subdomain) so the zone-wide token covers only it**; otherwise accept a zone-wide token on the witness.

## 10. What this design does not do

- Nothing promotes by itself; the witness flips DNS only after a signed record.
- A failover loses the asynchronous lag (unmeasured until P1) for everything outside the synchronous classes.
- The tape segments are not on the standby (Q2), and the home services do not run on Node A until H.
- The paper's store is protected by its snapshot plus the tape tail, as before.
- Nothing here is built.

## 11. The stations

| Station | Scope | Class, review |
| --- | --- | --- |
| **P1 (new, being built)** | PostgreSQL 17 streaming standby on Node A; base backup and WAL archive to S3 by pgBackRest or WAL-G, write-only for the servers if the tool allows (D5b); `synchronous_standby_names` set, cluster default `local`; the three PostgreSQL facts of section 3 proved; the lag and the archive position measured on the real servers (D1); the synthetic drill of section 6; the first point-in-time restore from S3 proved (it gates D7) | red (checkpoint and route of all PostgreSQL data), two seats |
| **P2 (new)** | sign-in and mail into PostgreSQL, as sub-stations, each red, two seats: **P2a** auth's schema, store and every reader of `auth.db` (section 1) on PostgreSQL, the deletion ledger beside it; **P2b** mail's routing and per-owner tables and the attachments; **P2c** for each, a copy tool, a parity check of every table, and a cutover in a window the owner names; **P2d** the outbox and per-transaction synchronous commit for spend (the gateway's spend file into a row), mail sends and owner acts. Protected surfaces: auth and session, sign-in and mail data, gateway spend. **No data is deleted; the SQLite files stay, read-only, until a proved cutover, and their removal is a later owner-confirmed act.** The nightly `.backup` staging leaves with the cutover | red, two seats each |
| **W-DNS (new)** | section 5's additions to C1 and the servers' route that serves the epoch records, after the watcher is installed and its record read; the owner creates the Cloudflare token | red (deploy routing), two seats |
| C1 | install the witness as WITNESS.md says (D4: now); no receiver (D9) | as the mission |
| H | the home services startable on Node A against the promoted standby | red, two seats |
| B1, B2, B3 | restic on both servers; snapshots, tape tail and the nightly backup to S3; the restore drill | as the mission |
| U1 | the epoch record, its readers, the promote command of section 4 and the equality rule; no Litestream | red, two seats |
| U2 | the drill of section 6 on the drill account, after P1, P2, H and U1 | red |
| N1, R1, T1 | as the mission | as the mission |
| ~~S0, E1~~ | retired with Litestream | |

### For the mission file

1. Add P1, P2 and W-DNS; delete E1 and the Litestream parts of U1 and U2. **The mission file already has a station P1, "a person's own machine"; it needs a new name** (the lead's edit).
2. D1, D2, D3, D4, D5, D6, D7, D8 and D9 take the rulings of 2026-12-08 ~23:00Z; C1's scope drops the receiver and gains W-DNS.
3. `must_preserve`'s "nothing promotes by itself" stands; add "the witness changes DNS only on a verified epoch record".
4. The conjecture's `delta_o` measures PostgreSQL's lag and archive position on the real servers, not Litestream.
