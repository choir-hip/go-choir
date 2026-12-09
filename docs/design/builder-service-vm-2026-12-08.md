# The builder service VM and its job queue

Standing: undecided | kind: wanted | settled-by: nothing yet; one agent's reading of origin/main and the lanes w1-reach, w2-secrets, w3-image and w12-proofs on 2026-12-08, revised once after two review seats rejected the first draft (dispositions in section 9); the owner has not accepted it

The owner, 2026-12-08: "we should be using service vms on nodes a and b to offload some compute", "should be doable with the choir cli". Target: a Mac agent runs `choir service job submit --lane <branch> --follow -- scripts/gates --ci`, reads the log, and gets the job's exit code; the work runs in a builder service VM on Node A. Nothing here is built. Names marked *new* do not exist yet.

**Trust model.** Submitters are the owner and the owner's agents (one operator roster) and trust each other; a job's *code* is unreviewed lane code and is the adversary. A builder result is **advisory**: never landing evidence; landing still reads lane CI.

## 0. Estimate, and the three-day version

**Estimate as written** (builder-days, one builder each, review rounds included): BV2 3 (a new database, corpusd routes and ticker, two scopes, five CLI commands, the proof script, two seats); BV3 4 to 5 (runner, job unit and polkit rule, image with a writable nix store, overlay caches, per-service weights, the declaration, W1 to W3 landed first); BV4 1 to 2. About 9 days: more than a week.

**The three-day version** is the smallest builder a Mac agent can use (BV2 about 1.5 days, BV3 about 2 with the per-service CPU weight, BV4's drills cut to two: about 3.5 days):

- One builder, one job at a time. Submit names a commit already pushed to `lane/<branch>` (lanes are pushed for CI anyway); no bundle.
- The lease and the corpusd ticker stay (they are the only writer of `lost` and `timed_out`); no other sweep.
- No streaming: the runner posts the whole log once with the result (64 MiB bound, else its last 64 MiB); `--follow` polls the state and prints the log at the end.
- Per job: the transient unit as uid `job`, private `/tmp`, cgroup kill, a wiped workspace. No shared Go caches (each job builds cold); the nix store is kept, since jobs write it only through the daemon as untrusted users.
- CPU weight: option C, the owner's ruling (Q5): a per-service `cpu.weight` of 25 in BV3 (the half day in its estimate). Fixed weights are the first step; the design leaves room for a priority that adapts to load, not built now.
- Deferred: bundles and unpushed lanes, live logs, cache overlays, per-service `io.weight`, the other drills, a second builder.

Red surfaces it still touches: auth (two scopes and their proxy tables), corpusd (the `jobs` database), the Node A service declaration and its secrets disk. Safety cost: cold Go builds make each job slower, not less safe; under contention the builder takes a quarter of a computer's share (option C), bounded at 5 cores by `cpu.max`; only the key and reach drills are run before use.

## 1. The job queue

**Custodian: corpusd, in a database of its own, `jobs`** (*new*), with corpusd its only reader and writer. Not `graph`: the podcast queue is stored as object-graph objects (`internal/platform/podcast.go:37-39`), and build jobs are not published objects. Not vmctl's `control`: it holds placements and the epoch fence. Desk custody (`docs/choir-doctrine.md:414`, I26) governs data inside a computer; a build job belongs to none, so its custodian is a host service.

A job: random 128-bit id, submitter, argv, base commit (on public `origin/main`), head commit, a git bundle of `base..head` (raw body, at most 16 MiB; the lane need not be pushed), deadline (default 2 h, server maximum 6 h), state, lease token, `lease_expires` (database clock), `cancel_requested`, next log sequence, exit code, finish time. The ticker also deletes terminal jobs past retention.

| State | Entered by | Leaves to |
|---|---|---|
| `queued` | submit | `claimed`, `cancelled` |
| `claimed` | claim: one row, oldest first, `FOR UPDATE SKIP LOCKED`, new lease token, lease 300 s | `running` (first heartbeat), `lost`, `cancelled`, `timed_out` |
| `running` | heartbeat with the token; each extends the lease | `succeeded`, `failed`, `cancelled`, `lost`, `timed_out` |

**Writers of every transition.** Builder calls carry the token and are one conditional `UPDATE ... WHERE id = $1 AND lease_token = $2 AND state IN ('claimed','running')`; zero rows is a typed `lease_gone` and changes nothing. A corpusd ticker (*new*, every 15 s, one statement each) moves expired leases to `lost` and past-deadline jobs to `timed_out`; whichever `UPDATE` commits first wins, the other matches zero rows. Cancel on a queued job ends it; on a leased job it sets `cancel_requested`, answered in the next heartbeat; on a terminal job it is a no-op returning the state. Log appends are allowed in `claimed`; a repeated sequence is idempotent, a gap refused. **A lost job is not re-run:** its workspace died with it, a silent rerun doubles the cost and hides flakiness, and the submitter decides.

**Bounds** (bounds on stored bytes and time, not on calls): 256 KiB per log chunk, 64 MiB of log per job (then `log_full`; the runner sends the last 1 MiB with the result), 20 GiB for the whole `jobs` database (submit refused `store_full`), 14 days' retention of terminal jobs. No per-submitter quota: there are no stranger submitters, the capacity bounds and store total above are the limits, and queue starvation by a roster key is an accepted residual. The 16 MiB bundle refusal is intended.

## 2. The builder's pull loop and its key

`cmd/builder-runner` (*new*) runs as its own uid `builder`, never root, as a systemd unit that reads its key through `LoadCredential` (the podcast worker's way, `nix/podcast-worker.nix` in lane w3-image). **One job at a time**: the runner claims only when no job unit of its own is live and the data disk holds the job's image plus 20 GiB (else it waits, claiming nothing; the job stays queued). Loop: claim (5 s pause when empty); heartbeat at once and then every 15 s from its own goroutine, independent of log upload; start the job (section 4); stream the log; post the result. It reaches the platform by its public name over 443 (worker slice D-W8, branch `svc-worker-design`) and serves only `/health`.

The key holds one scope, **`service:builder`**, on the operator account. Both new scopes are added to `validScopes` (`internal/auth/handlers.go:1701`), and `authorizeAPIKeyScope` (`internal/proxy/handlers.go:658`) gains one clause per scope, each passing only its own table of exact method and path pairs, as K1 does for `operator:podcasts` (`handlers.go:668`, `podcastWorkerKeyRoutes`). Builder table: `claim`, `bundle`, `log`, `heartbeat`, `result` under `/api/platform/operator/builder/` (ids in the query). `authorizePlatformOperator` still checks the roster. The key file `builder-api-key` arrives on W2's secrets disk.

## 3. The CLI

`choir service job submit|logs|result|list|cancel` (*new*), declared once in `cmd/choir/registry.go` (CLI and MCP). Scope **`service:jobs`**, table of exact pairs under `/api/platform/operator/`: `POST jobs` (submit), `GET jobs` (list), `GET job` (result), `POST job` (cancel), `GET job/log`. The owner's passkey session, or a key with that scope on a roster account and not bound to a computer, may call it. Every roster holder sees every job (the trust model).

`submit --lane <branch> [--deadline 2h] [--follow] -- <argv>` refuses a dirty tree; base is the merge base with `origin/main`. With `--follow` the CLI exits with the job's code when it ran to the end, and with 255 otherwise, printing the state as its last stderr line; `result` is the authority for the state.

## 4. Isolation

- **One job, one transient unit.** The runner starts `builder-job@<id>.service` (*new*; a polkit rule lets uid `builder` start and stop only that template; `BindsTo=builder-runner.service`, so the job stops when the runner does) as the fixed uid `job` (one job at a time and a cgroup kill leave nothing of the previous job for that uid to meet), `PrivateTmp`, `PrivateDevices`, `ProtectSystem=strict`, `ProtectHome`, `NoNewPrivileges`, and one writable path, its workspace. A unit's environment is its own, never the caller's, so the key cannot be inherited; the credentials directory is the runner unit's only. Stop kills the unit's whole cgroup (`KillMode=control-group`), so a double fork leaves nothing.
- **Workspace**: a fixed-size ext4 image per job (40 GiB, loop-mounted, owned by `job`, the podcast spool pattern). **Cleanup on every end:** after the result, on `lease_gone`, on a heartbeat answering cancel, and at the deadline, the runner stops the unit, unmounts and deletes the image before it claims again; at its own start it stops every `builder-job@*` unit and deletes every image it finds, so a runner crash leaks nothing past its restart. The job itself verifies and unbundles the bundle into a fresh clone made with `--reference` to the runner's mirror, with `core.hooksPath=/dev/null`, `protocol.file.allow=never`, no submodules, no LFS. The runner only fetches the base by commit id from GitHub into its mirror; the job cannot write the mirror.
- **Caches** are the runner's and read-only to the job: `GOMODCACHE` and `GOCACHE` are overlay lower layers, filled by the runner at each new `origin/main` (`go mod download` with `GOSUMDB` set, `go test -run '^$' ./...`: compiling reviewed code); the job's writes go to an upper layer in its workspace and are discarded. Nix: the job is not a trusted user of the daemon, the build sandbox is on, substituters are fixed with their keys; the store is shared. The guest needs a writable store over its read-only image (*new*: data-disk overlay; unproved, U1).
- **Reach** is W1's `{dns: true, public_tcp: [80, 443]}`. Destination filtering already exists and covers every service tap: mangle `PREROUTING -i vm-+` jumps to `CHOIR-GUEST-EGRESS` (`internal/vmmanager/guest_egress.go:86-112`), which drops every address local to Node A except the host service ports 8082 to 8088 on the tap's own address (`guest_reach.go:8-20`; 443 is not among them: SEC-03), and a service tap's INPUT then drops even those, since nothing it starts is established (`internal/vmmanager/service_tap.go:59`, on main). It also drops 10/8 (every guest's /30 and the tunnel), 172.16/12, 192.168/16, CGNAT, link-local and loopback (`:65-80`). So 443 to Node A's public address, another guest, the tunnel or a metadata address is dropped. The platform's public name resolves to Node B's public edge, which is not local to Node A, so the builder's 443 to it is a public destination and passes, exactly as any internet client's does; the builder holds no tunnel or site key, and the edge trusts no source address. The builder therefore runs only on a host that is not home (D-W8).
- **Credentials**: the secrets list is exactly `[builder-api-key]`, pinned by a nix evaluation test; no deploy, AWS, restic, ssh, GitHub or site key.
- **Residual**: a stolen builder key can claim queued jobs (starving the real builder), read their bundles (unpushed code of a public repository, so a secret committed by mistake too) and post results under its own leases, until revoked.

## 5. Sizing and Node A safety

Node A: 12 cores, 31 GiB (`docs/design/multi-host-2026-12-02.md:90`). The builder: 4 vCPU, 8192 MiB, a 96 GiB data disk (fixed-size image), `GATES_JOBS=4`; the runner runs `nix-collect-garbage` between jobs when the disk's free space falls under 20 GiB. Reused from every service: the jailer, `cpu.max` at vCPUs plus 1 (5 cores at most), `memory.high` at memory plus 1 GiB, swap 0, VMM `oom_score_adj` 900 against a computer's 500 (`internal/vmmanager/service_launch.go:51`). *New*: a per-service `cpu.weight` and `io.weight`, the value the owner's choice (Q5; today one global `VMCTL_JAILER_CPU_WEIGHT`, `internal/vmmanager/config.go:273`), with a test. Any ratio holds only between siblings under the jailer's cgroup parent; computers launched without the jailer are not its siblings, and BV4 reads the tree. `serviceBudget` rises to cover builder and podcast worker; `minFreeMemMiB` 4096 and `minFreeDiskGiB` 20 refuse a start that would cross them.

## 6. Reuse and new

Reused: the service VM kind, W1 and the global egress chain, W2, `nix/service-guest.nix`, W3's narrow-source image, the podcast spool and `LoadCredential`, K1's route table, `authorizePlatformOperator`, the proxy-to-corpusd forward, the CLI registry. New: everything marked *new* above.

## 7. Stations

Each red station needs a claim in `docs/calibration/claims/`, a `docs/changes/` entry, `Ring-Expedite`, two seats, and `Security-Effect` trailers where `scripts/check-guest-security-epoch` asks.

| Station | What | Class | Proof | Rollback |
|---|---|---|---|---|
| BV2 | `jobs` database, corpusd routes and ticker, proxy routes, scopes, CLI | red (auth) | *new* `scripts/proof-builder-queue` on staging plays the builder: every transition; `lease_gone` after expiry; result against `timed_out` race; each scope refused on the other's table; a computer-bound key refused; `store_full` | revert; revoke keys; drop the `jobs` database |
| BV3 | Runner, job unit, image, Node A declaration, per-service weights; needs W1, W2 and W3 on main (lanes w1-reach, w2-secrets, w3-image; w12-proofs carries their proofs) | red (vmctl, guest) | `choir service job submit --lane <proof lane> --follow -- scripts/gates --ci` gives the last line and exit code of that commit's lane CI step; a broken-gate lane exits 1 | remove the declaration and deploy; revoke the key; revert |
| BV4 | Drills, then `skills/choir-cli` | yellow | drill job 1 tries the key file, `/proc/1/environ`, the runner's credentials directory and a write to `GOCACHE`'s lower layer, leaves files in `/tmp` and `/dev/shm` and a double-forked child; drill job 2, run next, finds none of them and no image of job 1; both connect on TCP 443 to the platform's public name (must pass: the control) and to Node A's public address, a 10/8 guest, 169.254.169.254 (must fail); a nix evaluation test fails if `job` is a trusted nix user; a job killed by cancel and one by deadline leave no unit or image; the lead reads `oom_score_adj`, the cgroup tree and the podcast worker's `cpu.weight` on Node A, and the worker's episode time before and after; the lead reads `oom_score_adj` and the cgroup tree on Node A | revert |

## 8. Owner questions, each with a default

- **Q1** Queue in corpusd's own `jobs` database. Default stands.
- **Q2** A second builder on Node B. No for now. Default stands.
- **Q3** Bounds: 16 MiB bundle, 64 MiB log, 20 GiB store, 6 h deadline, 14 days. Default stands.
- **Q4** Uncommitted changes in a submit: no. Default stands.
- **Q6** A per-job builder token in place of one key: no until a key is seen misused. Default stands.
- **Q5, ruled by the owner: how much CPU a service gets when Node A is busy.** It bounds how fast builds and transcription run. When Node A is not contended every option gives the builder its full 4 vCPU (5 cores with `cpu.max`) and the podcast worker its 2; weight decides shares only when demand passes Node A's 12 cores. Shares below are arithmetic for an example of five busy computers at weight 100 each and the builder busy, not measurements:

  | Option | Service weight | Builder's share under full contention | A job's time then | Each busy computer's share |
  |---|---|---|---|---|
  | A | 100, as a computer (no new code) | 1/6 of 12 cores, about 2 cores | about 2 times its uncontended time | 1/6 (1/5 without the builder) |
  | B | 50 | 50/550, about 1.1 cores | about 4 times | about 1/5.5 |
  | C | 25 | 25/525, about 0.6 cores | about 7 times | about 1/5.25, nearly as if no builder ran |

  C protects people's computers and keeps builds fast whenever Node A is idle, which today is most of the time. Decided: option C, weight 25. The owner, 2026-12-09: "yes, sounds good. the point is for the compute platform to be adaptive. the 1/4 priority is a good start at that. we are just at the very beginning of this."

## 9. Review dispositions (seat 1 Sonnet, seat 2 DeepSeek, on e45167bf6)

| Finding | Disposition |
|---|---|
| S1-1 scopes cannot pass the proxy | Adopted: `validScopes` and one clause per scope with exact tables (section 2, 3) |
| S1-2 the 32 MiB bound does not exist; totals unbounded | Adopted: explicit bounds and a store total (section 1) |
| S1-3, S2-B2 no writer for `lost`, `timed_out`; races; first heartbeat late | Adopted: ticker, conditional updates, heartbeat at claim, lease 300 s (section 1, 2) |
| S1-3 Restarts cite a stretch | Adopted: reasons stated on their own |
| S1-4, S2-B1 cross-job isolation; untrusted checkout; cache poisoning | Adopted: transient unit per job, private tmp, cgroup kill, job-side checkout, read-only overlay caches (section 4) |
| S2-B3 unbounded ingest and deadline | Adopted in part: store total, maximum deadline, per-job disk image. Refused: per-submitter quotas, because no stranger can submit (rewritten in revision 3: the "No limits" rule is about model calls and was the wrong cite) |
| S2-B4 key inheritance; "nothing else" false | Adopted: runner not root, `LoadCredential`, job unit never inherits; bundle reading named as a residual (section 4) |
| S2-B5 egress by INPUT, wrong drill ports | Refuted on the filter: `guest_egress.go:65-80,86-112` drops local and private destinations for every `vm-*` tap. Adopted: the drill now tests the allowed port to denied destinations |
| S2-B6 queue in `graph` violates custody | Verified and adopted: podcast data are object-graph objects (`platform/podcast.go:37-39`); the queue gets its own database |
| S1-5 disk, io.weight, global CPUWeight, sibling weights | Adopted (section 5); sibling check in BV4 |
| S1-6 stolen key reads bundles, starves queue | Adopted as a residual (section 4) |
| S1-7 cites of things not built | Adopted: marked *new* |
| S1-8 I26 cite wrong | Refuted: the custody sentence is inside I26 (`choir-doctrine.md:409-428`); line added |
| S1-9 process | Adopted (section 7) |
| S2 `--follow` exit collision | Adopted: 255 plus the state line; `result` is the authority |
| S2 any roster holder reads any job | Kept, stated as the trust model |
| S2 lease against public ingress outage | Adopted: 300 s on the database clock |
| S2 base missing from mirror | Adopted: fetched by commit id |
| S2 sizing and worst-case admission | Deferred to BV4's measurement: the start floors and OOM order hold, the count of computers is Node A's today |
| S2r2-B1 no cleanup for `cancelled`, `timed_out`, `lost`; images leak | Adopted: cleanup on every end, `BindsTo` the runner, a sweep at runner start, a free-disk check before claim (sections 2, 4); drilled in BV4. No BV2 contract change |
| S2r2-B2 the 443 claims disagree | Fixed in the text, refuted on the mechanism: the platform is Node B's public edge, not local to Node A; the local exception is ports 8082 to 8088 (`guest_reach.go:8-20`), not 443, and a service tap's INPUT drops those too (`service_tap.go:59`, main). The drill now has a passing control (the platform's name) beside the failing targets. No BV2 contract change |
| S2r2-B3 concurrency undefined | Adopted: one job at a time, admission by free disk before claim; the cross-job drill is sequential. No BV2 contract change |
| S2r2 non-blocking: `service:jobs` table, fields, retention, `DynamicUser` ownership, nix trusted users, podcast weight, prerequisites, starvation, "No limits" cite | Adopted in text; `DynamicUser` replaced by the fixed uid `job`. Fields and retention already exist in lane bv2-queue (`internal/jobqueue/queue.go:55,92,433`) |
