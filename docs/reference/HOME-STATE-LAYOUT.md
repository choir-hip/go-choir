# Home's state layout: what Node B writes durably, where, and the move into one subvolume

Station B2 of [the planned-switch design](../design/planned-home-switch-2026-12-06.md)
and "The one-time move on Node B" of [the multi-host design](../design/multi-host-2026-12-02.md).
Everything here was read from the repository on 2026-12-07 (`nix/choir-home.nix`,
`nix/choir-site.nix`, `nix/node-b.nix`, `nix/postgresql.nix`, `nix/embedder.nix`,
`nix/choir-site-seam.nix`, `scripts/off-host-backup.sh`, the Go services'
defaults) and from the NixOS module sources in the Nix store. **Nothing on the
host was read.** What only the host can answer is in "What the lead checks",
each as a read-only command that prints no secret. A fact marked *host* below
is such a question.

Status: the inventory, the two read-only modes of `scripts/home-state-move`
(`--check`, `--rehearse`) and, since station B2-3, the move itself (`--plan`, `--move`,
`--verify`, `--open`, `--rollback`, `--status`; "The move (B2-3)" at the end) are built; the gate
script has its fence verb. The layout change (the mount, the gate unit, the units' paths) is
**not built here**; "The split" says why and in what pieces. Nothing of the move has run on a host.

## Facts that decide the shape

1. **There is one directory, `/var/lib/go-choir`, and everything is in it**: the
   file store, sign-in, mail, the gateway's files, the secrets, the deployed
   binaries, the guest images, the computers' disks, the deploy's receipts.
   The units' `ReadWritePaths` are mostly that whole directory (the gateway's
   is `/var/lib/go-choir` itself). The standby wants about a third of it.
2. The old paths are on the root filesystem's `@` subvolume (`nix/disks.nix`:
   `/` is `subvol=@`, `/data` is `@data`, `/swap` is `@swap`; nothing in the
   repository puts state on `/data`). *host:* whether any of
   `/var/lib/go-choir`, `/var/lib/go-choir/platform-artifacts`,
   `/var/lib/postgresql` is itself a nested subvolume (the commands below).
   `--rehearse` finds the subvolume holding each source itself.
3. Every go-choir unit runs as **root** (no `User=`), so every file the
   services write is `0:0`. The one other owner is PostgreSQL, uid and gid
   **71**, which NixOS fixes (`nixos/modules/misc/ids.nix`: `postgres = 71`
   for both; the PostgreSQL module sets `uid = config.ids.uids.postgres`).
   So the pin of "every state owner's numbers" is two numbers that already
   are fixed; nothing needs declaring for the state trees. The check stays:
   `find <state> ! -uid 0 ! -uid 71` is empty.
4. The controller (vmctl) keeps its records **in the root of
   `vm-state/`, beside the computers' directories that hold the images**
   (`data.img`, snapshots, jail). Several of those paths are compiled into
   Go with no setting (the destructive-act log, the host-ops state, the
   retention manifest, the snapshot vault's roots file). A separate records
   directory therefore needs a Go change, not only a nix one.
5. NixOS writes a **symlink inside PostgreSQL's data directory**:
   `postgresql.conf -> /nix/store/...-postgresql.conf` (see "Finding for the shipping
   lane" below: the one link the module makes there). The shipped-snapshot standing check
   (`internal/stateship/source.go` `CheckStanding`, lane `state-ship`) refuses any symlink
   that leaves the subvolume, with no exception, so **unless it learns this one link the
   first `send` on Node B fails**. `--check` reports the link as a warning.

## Table 1: every path home writes durably on Node B

Paths are under `/var/lib/go-choir` (`$GC`) unless absolute. "Travels" is the
decision for the `state` subvolume: **yes**; **no, cache** (regenerable);
**no, identity** (belongs to this host); **no, secret** (must exist on both
hosts, must not be in a shipped snapshot: carried by the lead once, as the
planned-switch design 4.3 decided); **no, host-local** (a host's own
operation: not data of the cloud). "In place" is whether the file is
rewritten in place (or by rename) while running. Owner is `0:0` unless stated.

| # | Path | Written by | Size | Travels | In place | Referred to by absolute path elsewhere |
| --- | --- | --- | --- | --- | --- | --- |
| 1 | `/var/lib/postgresql/17` (NixOS default `dataDir`; *host*: confirm) | `postgresql.service` (owner 71:71, static); `go-choir-postgresql-roles` writes through the server | 53 GiB | **yes** | yes (WAL, heap) | `postgresql.conf` link to the Nix store (fact 5); `postgresql.auto.conf` is data; `pg_tblspc` and `pg_wal` links: *host* (none are made by the repo: no tablespace, no `initdbArgs`, no `wal_directory`); unit `StateDirectory = "postgresql postgresql/17"`; `RequiresMountsFor` |
| 2 | `$GC/platform-artifacts` (tape segments, objects, capture bodies, computer-inputs, `tape-sweep-archive`, `artifact-gc-log`) | `go-choir-corpusd` (`CORPUSD_ARTIFACTS_ROOT`); read by vmctl (`VMCTL_ARTIFACTS_ROOT`, `VMCTL_BASE_BLOB_ROOT`), checkpointd, the off-host backup, `cmd/ledger-witness` | 244 GiB (257.7 GB apparent), 1.30 M files (measured 2026-12-06) | **yes**, except the three rows below | segments are appended; objects are written once | env in `choir-home.nix` (`platformArtifactsDir`); compiled default `internal/platform/config.go` `DefaultArtifactsRoot`; `hostSecretPaths.platformSigningKey` and `.escrowKey` hide two files in it by absolute path; `scripts/off-host-backup.sh` `ART=`. Database rows name files relative to the root (`og_objects.body_ref`: `internal/stateship/refs.go`): *not* a stored absolute path; the databases were **not** scanned for the string (below) |
| 2a | `platform-artifacts/capture-fts` (full-text index, live SQLite files) | corpusd | *host* | **no, cache** (rebuilt by corpusd's catch-up; the backup excludes it) | yes | the backup's exclude list |
| 2b | `platform-artifacts/signing-key` | corpusd creates it | tiny | **no, secret** | no | `PLATFORM_SIGNING_KEY_PATH` default is `<root>/signing-key`; `hostSecretPaths.platformSigningKey` |
| 2c | `platform-artifacts/key-escrow-key` and `key-escrow-key.sealed` | the escrow activation script and corpusd (the KEK is `secrets/key-escrow-kek`) | tiny | **no, secret** | no | `CHOIR_KEY_ESCROW_KEY_PATH` (`escrowKeyPath`), `hostSecretPaths.escrowKey`, the activation's message text. The design says three key files; the repository names two here; *host*: the third |
| 3 | `$GC/auth` (`auth.db` + `-wal` + `-shm`, `account-deletion-ledger.jsonl`) | `go-choir-auth`; `go-choir-proxy` (`ReadWritePaths`); vmctl reads it (`extraReadOnlyPaths`, `VMCTL_RETENTION_AUTH_DB_PATH`); `cmd/maildctl` and `cmd/demo-account` default to it | about 1 GiB with mail | **yes** | yes (SQLite WAL) | `AUTH_DB_PATH`, `PROXY_AUTH_DB_PATH`, `VMCTL_RETENTION_AUTH_DB_PATH` in `choir-home.nix`; tmpfiles `z` rules on the three files; the gateway's `InaccessiblePaths`; the backup's sqlite capture |
| 4 | `$GC/mail` (`mail.db`, `raw/`, `attachments/`) | `go-choir-maild` | within the 1 GiB | **yes** | yes | `MAILD_DB_PATH`, `MAILD_STORAGE_ROOT`, `mailDir`, `hostSecretPaths.mail`, tmpfiles, `cmd/maildctl` constants |
| 5 | `$GC/gateway/` (`jev-transport-receipts.jsonl`, `search-health.db`) | `go-choir-gateway` | small | **yes** | appended / SQLite | **compiled in, no setting for the receipts**: `internal/gateway/jev.go` default `/var/lib/go-choir/gateway/jev-transport-receipts.jsonl` (`GATEWAY_JEV_RECEIPT_PATH` overrides); `CHOIR_SEARCH_HEALTH_PATH` overrides the other. The unit sets neither, so both live at the compiled default |
| 6 | `$GC/gateway-identities.json`, `anthropic-relay-spend.json`, `paid-spend.json` | gateway | small | **yes** | **by rename**, running | `GATEWAY_IDENTITY_STORE_PATH`, `GATEWAY_ANTHROPIC_RELAY_SPEND_FILE`, `GATEWAY_PAID_SPEND_FILE`; `hostSecretPaths.gatewayIdentities` hides the identities file from other units by absolute path and by inode (rename defeats a file bind: the design's note); the backup includes it |
| 7 | `$GC/codex-auth.json` (the ChatGPT token set) | gateway | tiny | **no, secret**, and the one that must be re-copied at the switch (a refresh token used after a copy invalidates it: planned-switch 4.3) | **by rename**, running | `CHATGPT_AUTH_PATH` in `gateway-provider.env`; `hostSecretPaths.codexAuth`; the backup excludes it by name |
| 8 | `$GC/front-importance/scores.json` | `go-choir-front-importance` (timer); corpusd reads | tiny | **yes** | by rename | `FRONT_IMPORTANCE_SCORES_PATH`, `CORPUSD_FRONT_IMPORTANCE_PATH`; compiled defaults in `internal/platform/config.go` and `internal/frontimportance/scorer.go` |
| 9 | `$GC/vm-state/` records at its root: `ownerships.json`, `recovery-conditions.json`, `ring-walk.json`, `ring-walk-history.jsonl`, `deploy-refresh-pending.json`, `host-ops-state.json`, `retention-manifest.jsonl`, the snapshot vault's roots file; and `receipts/` (`destructive.jsonl`), `cold-moves/` | `go-choir-vmctl` | megabytes | **yes** | rewritten by rename / appended | `VM_STATE_DIR`; `VMCTL_OWNERSHIP_PATH`'s *directory* decides the conditions, ring-walk, pending-refresh and cold-move paths (`cmd/vmctl/main.go`, `cold_move.go`); the receipts, host-ops state, retention manifest and vault roots follow `VM_STATE_DIR` with no setting of their own; compiled defaults `/var/lib/go-choir/vm-state` in `internal/vmmanager/manager.go`, `internal/vmctl/{cold_recover,pressure_reclaim,retention_prune,pulse}.go`; `scripts/off-host-backup.sh` reads `$VM_STATE/ownerships.json` (72 references to `vm-state` in the repository). Ownership rows may name VM directories: *host* check below |
| 10 | `$GC/vm-state/<vm-id>/` (`data.img`, snapshots, `persist/`, `credential.img`, console log, `fc-config.json`), `.jail`, `.data-image-templates` | vmctl, Firecracker, the jailer | hundreds of GiB | **no**: the computers' images are not state (design: "images and jail stay out"); a computer rebuilds from its tape | yes (disk images) | `VM_STATE_DIR`; images are reflink-cloned for the backup; **VM images and `data.img` are the files most likely to be `chattr +C`: *host* check**. Nothing in the repository sets it |
| 11 | `$GC/guest*/`, `guest-releases`, `guest-bases`, `guest-tools`, `guest-layered`, `services/`, `builder/` | activation scripts, vmctl, deploy | large | **no**, rebuilt by the deploy | – | `VM_GUEST_*`, `serviceExec` pointers `services/<name>/bin/<name>` |
| 12 | `$GC/secrets/` (internal token, issuer token, owner-act pair, home instruction and forwarding pairs, escrow KEK, `pg-app-password`, delegate token), `auth-signing/` (+ `demo/`), `unit-env/`, `*.env` files, `secrets/tunnel`, `secrets/offhost-backup`, `site/` (site key, a site only) | activation scripts (they **make** missing keys: the HAZARD list in `choir-home.nix`), `go-choir-postgresql-roles` (makes `pg-app-password` if missing), tunnel key unit | KiB | **no, secret** (design 4.3); `secrets/tunnel`, `secrets/offhost-backup` **no, identity** | mostly no | `hostSecretPaths` (the whole confinement of the units depends on these absolute paths, `InaccessiblePaths`); compiled-in: `internal/auth/demo_account.go` (`/var/lib/go-choir/auth-signing/demo/...`), `cmd/demo-account` token path |
| 13 | `$GC/offhost-backup/` (status, restic cache, staging) | the backup units (`StateDirectory = go-choir/offhost-backup`) | cache + up to 45 GiB staging | **no, host-local** | yes | `OFFHOST_STATE_DIR`; the staging holds database dumps while a run lasts |
| 14 | `$GC/host-build/`, `growth-meter/`, `alerts/`, `cold-move-stuck/`, `host-room/computer-owners.json`, `runtime/`, `snapshot-vault*` (not imported) | corpusd's host build, the meter timers, host-alert units, vmctl | MiB to GiB | **no, cache / host-local** | various | `CORPUSD_HOST_BUILD_STATE_DIR`, `GROWTH_DIR`, `roomOwnersPath` |
| 15 | `$GC/deploy-receipt.json(.previous)`, `ci-gate-floor(.lock, -bootstrap)`, `ci-gate-epoch-mode`, `prebuild-results`, `deploy-failures`, `platform-release.json` | the CI deploy gate and program (root) | KiB | **no, host-local** (the deploy's own state; the floor is per host) | by rename | compiled: `internal/proxy/execution_identity.go`, `internal/buildinfo/buildinfo.go` read `deploy-receipt.json` |
| 16 | `$GC/platform-dolt`, `corpus-dolt`, `files` (legacy; kept "until C5 deletes it") | nobody now | *host* | **no** (legacy) | no | the module's let-bindings only. *host*: whether they exist and how big |
| 17 | `$GC/goproxy`, `/var/lib/go-choir-goproxy`, `-pkgmirror`, `/var/lib/go-choir-embedder*` | `DynamicUser` units (goproxy, pkgmirror, the two embedders) | caches and a 310 MB model | **no, cache**; owners are **allocated** uids (below) | yes | `-cache-dir` flags |
| 18 | `/var/lib/searx` (secret key file dir, owner `searx`), `searxng.env` | searx | KiB | **no, secret / host-local** | no | `searxng.env` is made by an activation snippet if missing |
| 19 | caddy storage (`/var/lib/caddy`: certificates and ACME account; uid 239, static), `/var/lib/unbound`, `/var/lib/tailscale` if any | caddy, unbound | MiB | **no, secret / host-local** (the certificate is carried once: planned-switch P12) | yes | – |
| 20 | `/etc/ssh/ssh_host_*`, `/etc/machine-id`, `/root/.ssh` (the nix builder key), `/etc/choir/*` | the system | KiB | **no, identity** | no | – |
| 21 | `/opt/go-choir` (the deployed checkout: read by corpusd's host build), `/opt/go-choir-prebuild`, `/var/www/go-choir` (frontend) | the deploy | GiB | **no** (rebuilt by the deploy) | – | `CORPUSD_HOST_BUILD_SOURCE_DIR=/opt/go-choir` |
| 22 | `/var/log`, the journal, `/var/lib/logrotate.status`, `/var/lib/lastlog` | the system | – | **no** | – | `go-choir-log-age` env |

**Counts:** 22 rows (29 paths or path groups once the sub-rows are counted);
of which **8 travel** (rows 1, 2, 3, 4, 5, 6, 8, 9), 4 are secrets or
identities that must exist on both hosts and do not travel (2b, 2c, 7, 12 and
the key rows of 18, 19, 20), the rest are caches, host-local operations or
legacy.

### Owners and how their numbers are assigned

| Owner | Where it owns files | How the number is assigned | A problem for a second host? |
| --- | --- | --- | --- |
| root (0:0) | every go-choir unit's files, all state trees but row 1 | fixed | no |
| postgres (71:71) | row 1 | **static**: `ids.uids.postgres` and `ids.gids.postgres` in nixpkgs | no, while both hosts use the same nixpkgs module (they follow this repository's) |
| caddy (239) | caddy storage | **static** (`ids.nix`) | no; not in `state` |
| searx, unbound | their own dirs | **allocated** (not in `ids.nix`): the number is whatever the first activation drew | only if their directories ever travel; they do not |
| `choir-deploy` (system user, `nix/node-b.nix`) | nothing in a state tree | **allocated** | no |
| the `DynamicUser` units (goproxy, pkgmirror, the two embedders) | their `/var/lib/private/...` caches | **allocated per boot** | no; caches |
| `stateship` (lane `state-ship`) | none in `state`; reads it through sudo | declared by that lane's module | check when it lands |

So the state trees need **no uid declarations**. The command that confirms the
live numbers is in "What the lead checks".

## Standing conditions, as far as the repository can say

| Condition (`CheckStanding`, `FSProblems`) | Evidence in the repository | Verdict |
| --- | --- | --- |
| no copy-on-write-off file | no `chattr +C`, no `nodatacow`, anywhere in `nix/`, `scripts/`, `internal/`, `cmd/` (only a rejected option in `docs/design/small-object-storage-2026-10-31.md`) | likely true; **host** must confirm, `lsattr` over PostgreSQL's directory and the file store |
| no nested subvolume or mount under `state` | the mount of `state` itself is made by the layout change; `/swap` and `/data` are separate mounts elsewhere | by construction; `--check` finds nested subvolumes under the *sources* (inode 256) |
| no `autodefrag`, no `nodatacow` mount option | `nix/disks.nix` mounts `compress=zstd,noatime` only | true as declared; *host*: the mount as mounted |
| no qgroups | nothing enables them | *host* |
| no defragment or balance timer | no timer is named for either (checked on the host: none). **`go-choir-btrfs-headroom` runs `btrfs balance`** (data chunks under 20% used, metadata under 40%) from a daily timer when unallocated space is short (`scripts/node-b-btrfs-headroom`); the shipped snapshot's check looks for a timer by name and would not see it. `go-choir-host-disk-alarm` only reads | the move stops the headroom unit for the window; whether a balance during a shipped send is a hazard is for the state-ship lane |
| no symlink that leaves the subvolume | **`postgresql.conf` does** (fact 5) | **fails today**: needs the state-ship exemption |

## What does not travel, and why (decisions)

- `secrets/`, `auth-signing/`, `unit-env/`, `*.env`, the three key files in the
  file store, `codex-auth.json`: secrets. The two designs decided: carried by
  the lead once, by tar over ssh, never in a snapshot, never from a repository.
  A snapshot of them would put every key into a replica's retention set and
  into its rehearsal; and the `HAZARD` rule (activation makes any missing key)
  means a host that holds a *fresh* key where a copied one belongs is worse
  than a host that holds none.
- The tunnel's private key, host ssh keys, machine id, backup keys: identity.
- `capture-fts`: derived; excluded by the nightly backup for the same reason.
- `vm-state/<vm>/`: the computers' disks and snapshots are by design rebuilt
  from the tape and carried by a different mechanism (the mover). Putting 100s
  of GiB of live disk images in `state` would multiply every shipped pass.
- Gateway identities and spend files travel (the design's table lists them);
  `codex-auth.json` does not (it is a rotating refresh token: a copy goes
  stale).

## The layout the move produces (proposed; names are the script's table)

```
<STATE>/postgresql/17            row 1
<STATE>/platform-artifacts       row 2 minus 2a, 2b, 2c
<STATE>/auth  <STATE>/mail  <STATE>/front-importance
<STATE>/gateway/                 row 5 and row 6's three files
<STATE>/vmctl/                   row 9's records, receipts/, cold-moves/
```

`<STATE>` is a new subvolume `state`, mounted at its own path
(`/var/lib/choir-state` is the script's proposal; node-b.nix would set it).
Each service is pointed at its place under it: no per-tree bind mounts (the
design: "a temporary file and its target are always on one mount").

## The cutover: smallest number of states

**Not buildable as written in one change; here is the form and the reason.**
The tempting form is one commit that points every unit at `<STATE>` and
deploys onto a host whose data is still in the old places. A deploy cannot be
held, and CI deploys on every push to `main`, so any window of "deployed,
not moved" starts every writer on an empty directory (PostgreSQL's setup would
`initdb` a fresh cluster). The form with the fewest states:

1. **Paths first, behavior unchanged** (the layout's prerequisite; orange/red
   Go + nix, deployable any day): every state path becomes settable by one
   named variable per service with today's value as the default, and the
   five things that cannot be pointed away today get a setting (row 9's
   compiled paths into a `VMCTL_RECORDS_DIR`; the demo account's constants;
   the gateway's two defaults set explicitly). The three key files leave the
   file store by setting `PLATFORM_SIGNING_KEY_PATH` and
   `CHOIR_KEY_ESCROW_KEY_PATH` (nix only) and one copy in the window. This
   step has no state to be wrong in: the paths still are the old ones.
2. **The gate and the mount** (red, nix): `state` as a mount declared
   `noauto,nofail`; `choir-state-gate.service` (oneshot, `RemainAfterExit`),
   `Requires=`/`After=` of every writer, derived from the evaluated units'
   own paths. It succeeds only if `<STATE>` is a mounted subvolume (not a
   directory of the root filesystem), carries the move's marker
   (`.choir-state-move.json`: written **last**), and the marker names this
   host. Otherwise it fails, and every writer with it, loudly. This is a
   *correctness refusal*, not a switch: there is one layout. The seam for the
   planned switch's claim and epoch (B3) is the marker file's `phase` and
   `site_id` fields: the later station adds its checks to this same unit.
3. **Point the units at `<STATE>` and move, in one window**, in this order:
   stop (the script, from the unit list) → `home-state-move --move`
   (reflink copy, verify, marker last) → **the push of step 3's commit**
   → the deploy activates onto the moved layout → start. The commit is
   verified green on a lane branch beforehand and `prebuild` (the CI gate's
   verb) builds the closure; the window is the deploy's switch plus the
   move, not a build. If the deploy fails, the way back is the previous
   system generation (reads the old paths, which the reflink copy never
   touched) and `--rollback` (removes the marker; refuses once the new layout
   has run, unless told with `--lose-writes`, because writes since are only
   in `state`).

State table (old/new system × data moved × marker). "Refuses" means the gate
fails and no writer starts; nothing starts against a wrong directory.

| System | Data moved | Marker | What starts |
| --- | --- | --- | --- |
| old | no | – | everything, on the old paths (today) |
| old | yes (copy made, window open) | absent (written last) | nothing: the script holds the units stopped; a reboot starts them on the **old** paths, which are whole: the copy is garbage nobody reads |
| old | yes | present, then a failed deploy | the previous generation starts on the old paths (still whole); `--rollback` removes the marker; the copy is stale and a re-move first deletes it |
| new | no | absent | **refuses** (the gate): home is down. This is the combination a push outside the window would cause: land freeze until the window |
| new | yes | absent | refuses (a half-done move is never read) |
| new | yes | present | everything, on `<STATE>` |
| new | yes | present but not a subvolume or not mounted | refuses |
| new | yes | present, marker names another host | refuses |

There is no selector: after step 3 there is one layout. The old directories'
data is **removed only later, by the owner's word**, after the first confirmed
shipped pass and a passing rehearsal on Node A (design, "The one-time move").

## The window

Measured on Node B on 2026-12-06 (`--check --sample 2000`, then `--rehearse` twice
at the idle IO class, live host): **1,302,915 files, 995 directories, 291.5 GiB
apparent** (not 9.5 M files: that was the tape's older figure). Every tree is on
the root filesystem's subvolume `/@` (subvolid 256; `rw,compress=zstd:3,ssd,
discard=async,space_cache=v2`); quota groups off; no defragment or balance timer;
216.5 GiB free. `--check` took 65 s.

| Step | Measured |
| --- | --- |
| read-only snapshot of `/` | 0.3 s |
| reflink copy: postgresql 17.0 s, platform-artifacts 64.7 s, gateway 1.1 s, the rest 0.0 s | about 83 s |
| verification: files, directories, links, bytes, owners and modes equal in every tree (postgresql 1,991 files, 54,174,765,273 bytes; platform-artifacts 1,300,844 files, 257,707,176,070 bytes); 200 sampled files hashed, 0 differ | 109.2 s |

The first rehearsal (the numbers above) ran before the PostgreSQL step worked. The full
rehearsal at `04ec99e86` (exit 0, **233 s** for 1,303,434 files, 291.7 GiB apparent;
live host, idle IO class) measured the copy again, and PostgreSQL on it:

| Step | Measured, 2026-12-06 |
| --- | --- |
| reflink copy: postgresql 22.1 s, platform-artifacts 58.0 s, gateway 0.7 s, the rest 0.0 s | about 81 s |
| total rehearsal (snapshot, copy, verify, PostgreSQL step) | 229 s |
| PostgreSQL 17.11 on the copy (owner 71:71): `pg_controldata` before | "in production" (a copy of a running server) |
| crash recovery and first connection | **1.0 s** |
| database `control` | 32,367,695,539 bytes; 378 relations and indexes, 0 invalid; 42 user tables, the largest `public.computer_event_append_receipts` 21,342,298,112 bytes (about 16.4 M rows) |
| database `graph` | 21,703,079,603 bytes; 303 relations and indexes, 0 invalid; 14 user tables, `og_objects` 4.5 GB |
| `pg_amcheck` of the 3 largest tables | `control` clean in 60.5 s; `graph` clean in 60.8 s |
| clean (fast) shutdown | **0.5 s**; `pg_controldata` after: "shut down" |
| start on the cleanly shut down copy | **0.5 s**; second shutdown 0.5 s |
| the PostgreSQL step as a whole | 124.1 s (mostly the structure check) |

**Latest measured run** (2026-12-07, live host, `9b110ed30`'s files, with the live paths hidden from
the server by an empty tmpfs and the link check in place): exit 0 in **220 s** for 1,304,163 files,
292.0 GiB apparent; crash recovery and first connection 0.5 s; `pg_amcheck` of the three largest
tables clean in both databases (57.7 s and 59.5 s); clean shutdown 0.5 s. Afterwards only the empty
lock file remained. The Linux/btrfs tier of `scripts/test-home-state-move.sh` also passed on the
host the same day (49 checks, one SKIPPED line for the needs-root case it must not run as root).

So the database stops and starts in about a second each way on this data. The
free-space and time floors, the snapshot and the scratch directory were all gone after the
run, the live PostgreSQL stayed active and the front page answered 200.

So **copy plus verify is about 3.2 minutes** on the live host at idle priority;
with the services stopped it is not slower. The window is that plus PostgreSQL's
clean stop and start (the rehearsal's PostgreSQL step prints both; see below), the
deploy's switch and the start of about 25 units. The owner approved about 15
minutes and, since, up to 20. The comfortable margin means the move needs no
twice-copy trick. The sample line of `--check --sample` is a rate for a class of
file (small files per second, large files MiB per second), never a forecast of the
full copy: the first run extrapolated from large files and printed a figure 100
times too big.

## The split (why this change stops here)

The inventory shows the layout change is **four reviewable pieces**, not one:

| Piece | Class | What | Why separate |
| --- | --- | --- | --- |
| **A. This change** | yellow | the page; `scripts/home-state-move --check/--rehearse/--cleanup`; its test; the gate wiring | changes nothing on any host; the lead can run both modes tonight and read the real window |
| B2-1 paths | orange (Go + nix) | one named setting per state path; `VMCTL_RECORDS_DIR` for row 9 (receipts, host-ops, retention manifest, vault roots, cold-moves); demo-account paths; the gateway's compiled defaults set; the backup script and the disk scripts take the paths from one file; the key files out of the file store | touches vmctl, auth and the gateway code: each is a red surface by CLAUDE.md. Behavior unchanged, so deployable alone and inert |
| B2-2 gate and mount | red (nix) | the `state` mount, the gate, every writer `Requires=` it (derived from the evaluated units' paths), and the evaluation test (every writer's path under the root, the gate on every writer, `go-choir-autoputer-vm` derivation identical, Node B's system differing only in the listed units) | one reviewable nix change; refuses to start without the marker, so it is deployable **only in the window** |
| B2-3 the move | red | `--move`, `--rollback`, the marker, the unit list in code | needs 2-1's paths to copy to, 2-2's gate to read the marker |

Estimated: B2-1 is several hundred lines of Go and nix across six
packages and 20 or so scripts (72 references to `vm-state` alone). Doing it
in one change with the gate and the move would mix an inert refactor with a
change that takes home down if deployed out of order. The first is the safe
part; it should land first and prove, on staging, that every service reads
its paths from one place.

## Finding for the shipping lane: the store link in PostgreSQL's data directory

Read at the pinned nixpkgs (`fe13242281a6`, `nixos/modules/services/databases/postgresql.nix`,
`preStart`, line 781): after the first-start `initdb` branch the unit runs
`ln -sfn "${configFile}/postgresql.conf" "${cfg.dataDir}/postgresql.conf"` **on every
start**. That is the only link the module puts in the data directory. `pg_hba.conf` and
`pg_ident.conf` are not links: the module passes them as `hba_file` and `ident_file`
settings inside that store `postgresql.conf` (`pkgs.writeText`, lines 640 and 641), so they
are in the store, not in the data directory; the files `initdb` itself wrote there
(`pg_hba.conf`, `pg_ident.conf`, `postgresql.auto.conf`) are ordinary regular files and the
module removes `*.conf` only when `PG_VERSION` is absent. (Hostile or other `*.conf` in a
copy are the rehearsal's own concern: it sets the config on the command line.)

**The rule.** A symlink into `/nix/store` is *host configuration*, not state. Its target
exists only on the host whose NixOS generation wrote it; a restore on another host gets its
own link from its own module's `preStart` at the first start, and the replica's rehearsal
already ignores the link (it passes its own `config_file`). So the standing check must not
refuse it, and it must not ship it as if it were state. The check's exception should be as
narrow as the fact: the entry's name is exactly `postgresql.conf`, it is directly in the
data directory (the tree's top level), and its target begins with `/nix/store/`. Every other
escaping link (a `pg_wal` or tablespace link, any other store link, a link out of any other
tree) stays refused. A manifest that lists the file should list it as a link with its
target left out of the comparison (or leave it out, as it leaves out the secrets).

**Should B2-2 instead make the data directory free of it?** No. The only ways are to
override the module's `preStart` (a copy of upstream text that the next nixpkgs bump
silently diverges from) or to write the link somewhere else and pass `-c config_file`
(the module's `ExecStart` is fixed to the data directory's file). Both change the unit for
no gain: the link is correct as written, recreated at every start, and harmless once the
check knows what it is. The data directory also still holds the settings of
`services.postgresql.settings` only through that store file, so a restore on another host
needs nothing from this one.

## B2-1: one named setting per state path (orange; no behavior change)

What it does: every path of the trees that will move is named by one setting, and its
value is written in one place, so the layout change (B2-2) changes values and not code.
**Nothing moves on disk and every default is where the path always was.**

| Path | Setting (read by) | Value today | The one place |
| --- | --- | --- | --- |
| the controller's records: ownerships, recovery conditions, ring walk and history, pending refresh set, host guard state, retention manifest, snapshot vault roots, destructive-act log, cold-move receipts, a site's instruction state | `VMCTL_RECORDS_DIR` (`internal/vmrecords`, the only package that names them; every use goes through its functions. A guard test (`internal/vmrecords/vmrecords_test.go`) fails on Go code that names a record whole, split ("ownership"+"s.json"), through a constant, or as consecutive literal arguments of a path call; and on a script or nix file that names a record without naming the records setting. Its limits: a name built at run time, and code outside `internal/`, `cmd/`, `scripts/` and `nix/`; "receipts" and "cold-moves" are words or URL parts, so they are flagged only beside a state directory in a Go path call) | `VM_STATE_DIR`, `/var/lib/go-choir/vm-state` (unset means the state directory, as before) | `nix/choir-home-paths.nix` `state.vmRecordsDir` |
| the platform signing key and the key escrow's key (its sealed copy is `<key>.sealed`, beside it: that is the third file; no other key file is read from the store) | `CORPUSD_KEY_DIR` (`internal/platform`); the files' own `PLATFORM_SIGNING_KEY_PATH` and `CHOIR_KEY_ESCROW_KEY_PATH` still win | the artifacts root | `state.keyDir` |
| the gateway's Jev receipts and search-health database | `GATEWAY_JEV_RECEIPT_PATH`, `CHOIR_SEARCH_HEALTH_PATH` (existed; the unit never set them: they ran on compiled-in defaults) | `/var/lib/go-choir/gateway/...` | `state.gatewayDir` |
| the gateway's identity and spend files | `GATEWAY_IDENTITY_STORE_PATH`, `GATEWAY_ANTHROPIC_RELAY_SPEND_FILE`, `GATEWAY_PAID_SPEND_FILE` (existed, literals in nix) | `/var/lib/go-choir` | `state.gatewayFilesDir` |
| auth, mail, the file store, front importance | `AUTH_DB_PATH`, `PROXY_AUTH_DB_PATH`, `VMCTL_RETENTION_AUTH_DB_PATH`, `MAILD_*`, `CORPUSD_ARTIFACTS_ROOT`, `FRONT_IMPORTANCE_SCORES_PATH` (existed; literals in nix) | as before | `state.authDir`, `mailDir`, `platformArtifactsDir`, `frontImportanceDir` |
| the reviewer account's files (host command) | `AUTH_DEMO_CREDENTIAL_FILE`, `AUTH_DEMO_ACCOUNT_ID_FILE` (the service's settings; the command now reads them too); these are secrets in `auth-signing/` and do not move | the constants | not state |
| the backup | `OFFHOST_ARTIFACTS_DIR`, `OFFHOST_KEY_DIR`, `OFFHOST_AUTH_DIR`, `OFFHOST_MAIL_DIR`, `OFFHOST_GATEWAY_FILES_DIR`, `OFFHOST_RECORDS_DIR` (the unit's environment) | as above | the same attribute set |

**On a site** (Node A) the same vmctl code runs in site mode and writes into its VM state
directory: the instruction state (`.site-instructions.json`), the destructive-act log
(`receipts/destructive.jsonl`) and, if a vault is configured, the vault roots record. It
reads no ownership registry and runs no host guard, ring walk or retention. No nix module
of a site sets `VMCTL_RECORDS_DIR`, so all of them stay exactly where they are; setting it
on a site would move those three together. The directory is made (`vmrecords.Ensure`)
only when the setting is set.

**What B2-1 does not change** (named so B2-2 does not assume it): the `StateDirectory =
"go-choir/<name>"` lines (relative to `/var/lib`; B2-2 replaces them with the new paths in
`ReadWritePaths` and tmpfiles), PostgreSQL's `dataDir` (the module's default), the compiled-in
defaults of `internal/platform` (`DefaultArtifactsRoot`, `DefaultFrontImportancePath`),
`internal/frontimportance`, the operator tools' flags (`maildctl`, `ledger-witness`,
`choir-builder`) which take a flag, the manual steps printed by
`scripts/proofs/new-account-computer-deployed.sh`, and the host alerts and disk scripts
that read no state tree (they read `df`, `btrfs` and the journal). The retention
manifest's unused `ManifestPath` field is left as it is.

Literals replaced (the file and the line they were on before this change):

- Go, now through `internal/vmrecords`: `cmd/vmctl/main.go:79` (ownerships), `:106` (recovery conditions), `:246` (ring walk and history), `:410` (pending refresh); `cmd/vmctl/host_guard.go:19`; `cmd/vmctl/cold_move.go:55`; `cmd/vmctl/site_mode.go:119`; `internal/vmctl/retention_test_class.go:39,564`; `internal/vmmanager/receipts.go:43`; `internal/vmmanager/snapshot_vault.go:423,426` (and the directory sync of the record, `:471`).
- Go, key files and the host command: `internal/platform/config.go:80,81`; `cmd/choir-bundle/main.go:229`; `cmd/demo-account/main.go:61,64,67`.
- nix, now from `nix/choir-home-paths.nix`: `nix/choir-home.nix:252, 260, 313, 418, 420` (let-bindings and hidden paths), `:928, 939, 992, 1007, 1350, 1681, 2124, 2628, 2643-2645` (auth), `:1317, 1323` (front importance), `:2012` (the liveness probe's ownerships file), `:2147, 2172, 2173` (gateway files); added settings: `VMCTL_RECORDS_DIR` on vmctl, the growth, memory and forecast meters and the release retention; `CORPUSD_KEY_DIR` on corpusd; the two gateway paths; the six `OFFHOST_*` on the four backup units.
- scripts, now from those settings: `scripts/off-host-backup.sh:56, 57, 217-219, 257, 262, 264, 286, 287, 457, 484`; `scripts/node-b-guest-release-retention:320`; `scripts/node-b-growth-meter:586`; `scripts/paper-liveness-probe.py:100`; `scripts/chaos/lib.sh:51`; `scripts/vmctl_receipt_probe.mjs:24`, `scripts/vmctl_no_escalation_probe.mjs:25`, `scripts/vmctl_wedge_recovery_probe.mjs:23`.

Proof that nothing changed (`scripts/test-state-paths-eval.py`): every go-choir-b unit equals
the base's except `ExecStart` and the added environment entries above, each added entry at
the value the code defaulted to; timers, tmpfiles, hidden secret paths and firewall equal;
`go-choir-autoputer-vm` equals the base with this change's Go files applied.

## What the lead checks (read-only; none prints a secret)

Run as root on Node B. Names, modes, owners and sizes only.

```sh
# 1. where the old paths live
findmnt -no TARGET,FSTYPE,OPTIONS -T /var/lib/go-choir
findmnt -no TARGET,FSTYPE,OPTIONS -T /var/lib/postgresql
btrfs subvolume list /                       # subvolume names and ids
btrfs qgroup show / 2>&1 | head -2           # "quotas not enabled" is the wanted answer
systemctl list-timers --all --no-legend | grep -Ei 'defrag|balance|scrub'
# 2. PostgreSQL: data directory, links, tablespaces, owner
sudo -u postgres psql -Atc 'show data_directory'
find /var/lib/postgresql -maxdepth 3 -type l -printf '%p -> %l\n'
sudo -u postgres psql -Atc "select spcname, pg_tablespace_location(oid) from pg_tablespace"
stat -c '%u:%g %a %n' /var/lib/postgresql/17
# 3. numbers
getent passwd postgres searx unbound caddy choir-deploy | cut -d: -f1,3,4
getent group postgres | cut -d: -f1,3
# 4. what is in go-choir, by owner and mode (top level only)
find /var/lib/go-choir -maxdepth 1 -printf '%y %u:%g %m %p\n' | sort -k4
find /var/lib/go-choir/vm-state -maxdepth 1 -type f -printf '%u:%g %m %s %p\n'
find /var/lib/go-choir/platform-artifacts -maxdepth 1 -printf '%y %p\n'
find /var/lib/go-choir/platform-artifacts -maxdepth 2 -iname '*key*' -printf '%p\n'   # the third key file
find /var/lib/go-choir -xdev -type d -inum 256 -printf '%p\n'                          # nested subvolumes
# 5. copy-on-write off (slow on 1.3 M files; run with nice)
nice lsattr -R /var/lib/postgresql /var/lib/go-choir/vm-state 2>/dev/null | awk '$1 ~ /C/ {print $2}' | head
# 6. absolute paths inside the controller's records (directory names only)
jq -r '.. | strings | select(startswith("/"))' /var/lib/go-choir/vm-state/ownerships.json | sed 's#/[^/]*$##' | sort | uniq -c
# 7. size of the legacy trees
du -sxh /var/lib/go-choir/platform-dolt /var/lib/go-choir/corpus-dolt /var/lib/go-choir/files 2>&1
# 8. the two mount lines the move relies on
grep -c . /proc/self/mountinfo; findmnt -no UUID -T /var/lib/go-choir; findmnt -no UUID -T /var/lib/postgresql
```

Not determined from the repository, and why: the live data directory path
and its links (1, 2); whether any state is nocow (5; nothing in the repo sets
it, but a hand `chattr` is invisible to it); the third key file (4); stored
absolute paths inside the **databases** (a scan of 60 GiB was not run; the
Go code stores relative names for objects and tape, and no code path writes
an absolute path into a row that this reading found, but "no code found" is
not "no rows": scan the rehearsal's copy with `grep -rac '/var/lib/go-choir'`
on a throwaway copy); the sizes of rows 2a, 6, 9, 13 to 16.

## Running the two modes

```sh
# anything it would refuse, and the numbers; changes nothing (add --sample 2000 to measure clone speed)
sudo scripts/home-state-move --check            # --sample 2000 also clones sample files and prints per-class rates
# the whole copy and a throwaway PostgreSQL, no downtime; prints the timings; cleans up
sudo scripts/home-state-move --rehearse
sudo scripts/home-state-move --cleanup       # only after a killed run
```

On Node B the tools come from `nix-shell -p btrfs-progs e2fsprogs util-linux
findutils coreutils gawk iproute2 --run '...'` (the script says so when one is
missing). `--check` ends with `RESULT: nothing blocks the move` (exit 0) or
`RESULT: N blocker(s)` (exit 1). On Node B it printed the one `WARN` for the Nix-store link
`postgresql.conf` (not a blocker here; it is one for the shipped snapshot, fact 5), and
lists any unit that is in neither the stop list nor the not-stopped list, one per line.

`--rehearse` ends `RESULT: rehearsal passed; cleaning up`. Its PostgreSQL step prints,
in order: `pg_controldata` before (state and latest checkpoint); crash recovery and first
connection time; per database its size, relation and index counts, invalid indexes and the
three largest tables (name, bytes, row estimate); a time-boxed `pg_amcheck` of those tables
(`HSM_AMCHECK_SECONDS`, default 300 per database; a timeout says INCONCLUSIVE, never pass);
the clean (fast) shutdown time; `pg_controldata` after (state `shut down`); the start time
on the cleanly shut down copy; and the second shutdown. Those are the numbers "how long
does PostgreSQL take to stop cleanly and start on a copy" needs. It looks for the server's
binaries in the running unit's `ExecStart` (`systemctl show postgresql.service -p
ExecStart --value`, printing only the store path); `PG_BIN=<dir>` overrides.

Harmlessness, by construction (seat 2's review of `--rehearse`, 2026-12-07, tightened it):

- It writes only under `/var/lib/.home-state-rehearsal` (the parent of go-choir, not inside
  it: the throwaway server runs as the data directory's owner, uid 71, which cannot traverse
  `/var/lib/go-choir` (0750), which is never loosened; the scratch directory is 0711, the
  snapshots sit in a 0700 subdirectory, the scratch subvolume is 0711; all removed on exit)
  and one empty lock file beside it, `/var/lib/.home-state-rehearsal.lock`. It takes
  read-only snapshots and one scratch subvolume, and adds one network namespace named
  `hsm-rehearse`. `--check --sample` clones into the same scratch directory, never into the
  live tree, and removes it on every way out (a trap), `--cleanup` after a kill -9.
- **The server cannot reach live files.** It runs as the owner of the live cluster, and crash
  recovery writes, so a link in the copy that leaves it would be followed into live files.
  Before any server starts the script requires an empty `pg_tblspc` and refuses every link
  in the copy that leaves it, except the one NixOS link (`postgresql.conf`, directly in the
  data directory, into the store). The server also runs in a private mount namespace in which
  the live PostgreSQL directory, `/var/lib/go-choir` and the proposed state root are covered
  by an empty tmpfs of mode 0000 (`unshare --mount`): a path the link analysis missed lands on
  nothing. A path that cannot be hidden refuses. Both are tested (a planted tablespace link
  and a planted `pg_wal` link each refuse before any server starts; the hidden path is empty
  inside and untouched outside).
- **What it changes in the live filesystem, exactly:** it adds and removes `/var/lib/.home-state-rehearsal`
  (so `/var/lib`'s own mtime changes) and leaves one empty file, `/var/lib/.home-state-rehearsal.lock`,
  behind by design. The state trees themselves are not touched: the tier-C test compares the names,
  sizes, mtimes, owners and modes of every file of the fixture's trees before and after a rehearsal.
  The snapshot is of the whole subvolume, so a read-only copy of the root exists for the minutes it
  takes.
- **The tests cannot reach live state.** The script's test seams (`HSM_NOW`, `HSM_MOUNTINFO`,
  `HSM_TEST_FAIL_AFTER`, `HSM_TEST_HOLD_AFTER`) are refused unless `HSM_TEST=1`, and under
  `HSM_TEST=1` the script refuses any tree path (go-choir, the PostgreSQL directory, the scratch
  directory, the records) outside `$TMPDIR`. The test sets fixture paths for every invocation once,
  at its top. On 2026-12-06 a first version, run as root on Node B, set only `HSM_NOW` on one case and
  ran a real rehearsal against the live home (harmless: it is the same rehearsal, and it cleaned up);
  that is why.
- One run at a time: an exclusive lock (fd 8, closed for the server so an orphan cannot hold
  it) makes a second `--rehearse`, a `--cleanup` beside a run and a `--check --sample` beside a
  run refuse; a rehearsal also refuses while a deploy holds `ci-gate-floor.lock`.
- The snapshot pins extents while it lasts, so **deletions on the host free no space until it
  is removed**. A killed run (kill -9) leaves its read-only snapshot of the root in place until
  the next `--rehearse` or `--cleanup`; `--check` says so when it sees leftovers. There is no
  timer: the operational cost of a kill is a pinned snapshot until someone runs `--cleanup`.
  The floor (40 GiB free) refuses a start under it, and the run takes a few minutes.
- It never reads the secret directories (they are not in its table) and prints counts and
  sizes only. It does not stop, start or signal any host service; it signals only processes in
  its own namespace.

Proved on Node B on 2026-12-06: `--check --sample 2000`, and `--rehearse` at `04ec99e86`
end to end (the numbers above; its first two PostgreSQL attempts failed on a binary lookup
and on the scratch path, both fixed). Not proved: the tier-C test
(`scripts/test-home-state-move.sh` on Linux as root, a loop-mounted btrfs image) has not
run; the move itself is not built.

## The move (B2-3): what the program does and how to undo it

Design: `docs/design/home-switch-remaining-path-2026-12-07.md`, "B2-3" and "Window 1". Test:
`scripts/test-home-state-move.sh` (failure list M1 to M10 at its head). The program is the one the
lead runs in window 1; each step is journaled in `<dirname of go-choir>/.home-state-move/journal.json`
(an intent before an act that its undo needs, a completion only after its proof).

| Window step | Program | What it refuses or checks first |
| --- | --- | --- |
| before | `--plan --system <prebuilt system>` | read only; every refusal below; prints the units it would stop |
| 1 to 4 | `--move --system <prebuilt system> [--epoch N]` | not between 02:10 and 03:05 UTC; a deploy holds the gate's lock; a stateship send or process runs, or cannot be told; an active go-choir or postgresql unit that neither list names; a target system without the gate unit, without `subvol=@state` at the state root in its fstab, or with a unit that names the state root and does not require the gate; a running system that already has the gate; anything at the state root or `@state` already at the top level; a missing required tree or key file |
| 5 | the lead: `switch-to-configuration` with the doors shut | |
| 6 | `--verify` | the prebuilt system runs; gate and both fences admit; every unit that was active is active; PostgreSQL's identifier and the tape's head as recorded; the controller up, never restarted; both doors still shut |
| 7 | `--open` | repeats `--verify`, records the intent, opens the doors |
| abort A or B | `--rollback` | the running system is the one the move began on (switch back first); not after `--open` began unless `--lose-writes` |

`--move` shuts the two doors (Caddy and `go-choir-home-ingress`) by a runtime mask, stops every
active home unit, makes the read-only snapshot, makes `@state` at the filesystem's top level and
mounts it at the state root with the options of `nix/disks.nix`, reflink-copies every tree into
the layout above, verifies each tree, copies the three key files to the key directory (never over
a file that differs), writes `<state>/.choir-home.json` last by rename and reads it back, runs
`choir-state-gate check` and the fence against the real subvolume, and deletes only its own
snapshot. A rerun resumes only where the journal proves the copy whole and nothing has run since
(same boot, every unit still stopped); otherwise it refuses naming `--rollback`.

`--rollback` is safe to repeat after a kill. It sets the claim aside inside the copy first (so no
system can start on it), unmounts, **renames** `@state` to `@state.set-aside-<id>` (nothing is
deleted; deleting it is the owner's act), deletes the move's own snapshot, starts the units that
were active (PostgreSQL first), and opens the doors last. The old directories are never touched
by any mode. The doors stay shut across a failed step and across the system switch; a reboot
clears the runtime mask, and the system that boots is either the old one on the old paths or the
new one on a marked copy.

Not proved: no host has run it. The Linux and btrfs tier of the test (tier C of the test)
has not run. Open: whether `switch-to-configuration` exits non-zero when it meets the masked doors
(a masked unit that a changed unit would restart); the lead reads its exit status and the doors'
state, and `--verify` does not depend on that exit status.
