# The builder service VM and its job queue

Standing: undecided | kind: wanted | settled-by: nothing yet; one agent's reading of origin/main and the lanes w1-reach, w2-secrets, w3-image and w12-proofs on 2026-12-08; no review seat has read it and the owner has not accepted it

The owner, 2026-12-08: "we should be using service vms on nodes a and b to offload some compute", "should be doable with the choir cli". Target: a Mac agent runs `choir service job submit --lane <branch> --follow -- scripts/gates --ci`, reads the log, and exits with the job's code; the work runs in a builder service VM on Node A. Nothing here is built.

## 1. The job queue

**Custodian: corpusd's platform store** (PostgreSQL `graph`), behind the proxy, exactly as the podcast queue is today (`internal/proxy/podcast_clips.go`: a public operator route maps to a corpusd internal route that takes only the host credential). Desk custody (doctrine I26) governs data inside a computer; a build job belongs to none, so its one custodian is a host service. Not vmctl: its `control` database holds placements and the epoch fence, and a queue there widens a red surface for nothing. Two new tables, written only by corpusd: `builder_jobs` and `builder_job_log`.

A job holds: id, submitter, argv, base commit (on public `origin/main`), head commit, a git bundle of `base..head` (the lane need not be pushed), deadline (default 2 h), state, lease token and expiry, exit code.

| State | Entered by | Leaves to |
|---|---|---|
| `queued` | submit | `claimed` (claim), `cancelled` (cancel) |
| `claimed` | claim: one row, oldest first, `FOR UPDATE SKIP LOCKED`, a fresh lease token, lease 90 s | `running` (first heartbeat), `lost`, `cancelled` |
| `running` | heartbeat with the lease token, every 15 s; each extends the lease | `succeeded` / `failed` (result), `cancelled`, `lost`, `timed_out` |
| terminal | `succeeded` (exit 0), `failed` (exit n), `cancelled`, `timed_out` (deadline), `lost` (lease expired) | none |

Calls: **submit** (argv, base, head, bundle; refused over the proxy's body bound, 32 MiB); **claim**; **log append** (job, lease token, sequence, up to 256 KiB; a repeated sequence is idempotent, a gap is refused; at 64 MiB per job the store answers `log_full` and the runner sends only the last 1 MiB with the result); **heartbeat** (answers `cancel` when one was asked); **result** (exit code, with the lease token); **cancel** (sets `cancel_requested`; a queued job ends at once). Every call by the builder after claim carries the lease token; a stale token is refused, so a builder that lost its lease cannot write. **A lost job is never re-run** (CLAUDE.md, Restarts): the submitter resubmits. Bundles and logs of terminal jobs are deleted after 14 days by a corpusd sweep.

## 2. The builder's pull loop and its key

`cmd/builder-runner` in the guest loops: claim (5 s pause when empty), fetch the bundle, prepare the workspace, run `nix develop -c <argv>`, append the log each second or 256 KiB, heartbeat, post the result, wipe. It reaches the platform by its public name over 443, as the podcast worker does (worker slice D-W8), and serves only `/health`.

Its key carries one scope, **`service:builder`**, held by the operator account. The proxy admits that scope on a fixed table of exact method and path pairs (`claim`, `bundle`, `log`, `heartbeat`, `result` under `/api/platform/operator/builder/`; ids in the body or query, so paths stay exact), the shape of K1's `podcastWorkerKeyRoutes`, and `authorizePlatformOperator` still checks the roster. The key reaches the guest as the file `builder-api-key` on W2's read-only secrets disk, named by the site's nix and by nothing home sends.

## 3. The CLI

`choir service job submit|logs|result|list|cancel`, declared once in `cmd/choir/registry.go` (one declaration is the CLI command and the MCP tool). Scope **`service:jobs`**. Who may submit: the owner's passkey session, or a key with `service:jobs` on an account on the platform operator roster and not bound to a computer (`authorizePlatformOperator`, unchanged). Agents get owner-minted keys with only that scope, kept in the gitignored `.envrc.local`.

- `submit --lane <branch> [--deadline 2h] [--follow] -- <argv>`: refuses a dirty tree; head is the branch's commit, base its merge base with `origin/main`; uploads `git bundle create - base..head`. With `--follow` it prints the log as it arrives and exits with the job's code (`lost`, `cancelled`, `timed_out` exit 125, 130, 124). `--follow` is CLI-only; MCP callers use `logs`.
- `logs <id> [--after <seq>] [--follow]`, `result <id>`, `list [--state]`, `cancel <id>`.

A builder result is **advisory**, never landing evidence; landing still reads lane CI. That bounds what a false result costs (section 4).

## 4. Isolation

A job runs unreviewed lane code. The VM is the boundary.

- **Reach** is W1's `{dns: true, public_tcp: [80, 443]}`: GitHub (public, no token), the nix cache, the Go module proxy and checksum database, the platform's public name. The tap's INPUT rules are unchanged: no port of Node A, the tunnel or home's ingress.
- **Credentials**: the secrets list is exactly `[builder-api-key]`, pinned by a nix evaluation test: no deploy, AWS, restic, ssh, GitHub or site key. The mount is 0700 root; the runner reads the key; the job runs as uid `job`, which cannot (the podcast worker's feeds and decode split).
- **Workspace**: per job, `/var/lib/builder/ws/<id>`, owned by `job`, removed after the result (any PostgreSQL the tests start lives inside it). The job's processes are killed at result, cancel or deadline; a `job` process left over fails the runner's health until the VM restarts.
- **Kept between jobs**: the git mirror, the nix store (written only by the root daemon), `GOMODCACHE` (checked against the checksum database). `GOCACHE` is writable by `job`, so a hostile job can poison a later build: a named residual, acceptable only because results are advisory (Q3).
- A stolen builder key can claim queued jobs and post results under its own leases; nothing else.

## 5. Sizing and Node A safety

Node A: 12 cores, 31 GiB (`multi-host-2026-12-02.md`, physical bounds), shared with people's computers. The builder: **4 vCPU, 8192 MiB, 96 GiB disk** (nix store, caches, workspaces). Reused, true of every service today: the jailer, `cpu.max` at vCPUs plus 1, `memory.high` at memory plus 1 GiB, swap 0, VMM `oom_score_adj` 900 against a computer's 500 (`internal/vmmanager/service_launch.go`), so the builder dies first under memory pressure. New: a service's leaf takes `cpu.weight` 25 against a computer's 100, so people's computers win CPU contention four to one. In the guest the runner has `OOMScoreAdjust=-500`, the job 1000. The site's `serviceBudget` (defaults 4096 MiB, 64 GiB) rises to cover builder and podcast worker; `minFreeMemMiB` 4096 and `minFreeDiskGiB` 20 stay, so a start that would leave Node A below either is refused. No queue or rate cap.

## 6. Reuse and new

Reused: the service VM kind on main (catalog, ceiling, supervisor, jailer, tap, OOM score); W1 reach; W2 secrets disk; `nix/service-guest.nix`; W3's narrow-source image (an unrelated Go commit does not move it); the K1 scope and route-table pattern; `authorizePlatformOperator`; the proxy-to-corpusd forward table; the CLI registry; lane CI. New: two corpusd tables, their routes and sweep; proxy routes and two scopes; `cmd/builder-runner`; `nix/services/builder.nix` (nix daemon with an overlay store whose upper layer is the data disk, git, the runner); `cpu.weight` for services; five CLI commands.

## 7. Stations

| Station | What | Class | Proof | Rollback |
|---|---|---|---|---|
| BV2 | The queue: tables, corpusd and proxy routes, both scopes, the sweep, the CLI | red (auth) | `scripts/proof-builder-queue` against staging plays the builder with a `service:builder` key: submit, claim, log, heartbeat, result, cancel; a stale lease refused; each scope refused on the other's routes and a computer-bound key refused; `choir service job result` returns the posted exit code | revert; revoke both keys |
| BV3 | The runner and image; the `builder` declaration on Node A with W1 reach and W2 secret; `cpu.weight` | red (vmctl, guest) | `choir service job submit --lane <proof lane> --follow -- scripts/gates --ci; echo $?` prints the same last line and exit code as that commit's lane CI step; a lane with a broken gate exits 1 | remove the declaration and deploy; revoke the key; revert |
| BV4 | Isolation and safety drills, then adoption in `skills/choir-cli` | yellow | a drill job (`scripts/builder-drill` in a lane) reads the secrets mount, connects to the tap host address on 22 and 8082 to 8087, writes outside its workspace: each refused; a second job sees no file of the first; the lead reads the VMM's `oom_score_adj` 900 and its leaf's `cpu.weight` 25 | revert |

BV2 is independent of W1 and W2; BV3 lands after them.

## 8. Owner questions, each with a default

- **Q1** The queue in corpusd's platform store, not vmctl or a desk. Default: corpusd.
- **Q2** A second builder on Node B. Default: no; Node A only, as the brief says; a second declaration later is one nix entry, and claim is already safe for two runners.
- **Q3** Keep `GOCACHE` between jobs (fast, poisonable) or wipe it per job (cold builds). Default: keep, since results are advisory.
- **Q4** May `submit` carry uncommitted changes? Default: no; commit first.
- **Q5** Retention of logs and bundles. Default: 14 days.
- **Q6** `cpu.weight` 25 for every service, the podcast worker too. Default: yes.
