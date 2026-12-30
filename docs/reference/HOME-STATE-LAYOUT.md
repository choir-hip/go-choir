# Home's state layout: what Node B writes durably and where

Read from the repository on 2026-12-07 (`nix/choir-home.nix`, `nix/choir-site.nix`,
`nix/node-b.nix`, `nix/postgresql.nix`, `nix/embedder.nix`, `nix/choir-site-seam.nix`,
`scripts/off-host-backup.sh`, the Go services' defaults); **nothing on the host was read.**
A fact marked *host* is a question only the host can answer.

On 2026-12-08 the owner stopped the one-time move of this state into its own subvolume, and
the subvolume shipping that served it (see `docs/changes/2026-12-08-the-shipping-code-is-removed.md`).
Nothing here is a plan to move: this page says where the state is today. What a lost
server needs is the durable hosts mission (`docs/definitions/choir-durable-hosts-2026-12-08.md`).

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
   `/var/lib/postgresql` is itself a nested subvolume.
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

## Table 1: every path home writes durably on Node B

Paths are under `/var/lib/go-choir` (`$GC`) unless absolute. "Travels" was the
decision for a `state` subvolume that is no longer planned (2026-12-08); it is kept
because it still sorts the rows: **yes** (durable data); **no, cache** (regenerable);
**no, identity** (belongs to this host); **no, secret** (carried by the lead once,
never from a repository); **no, host-local** (a host's own operation: not data of
the cloud). "In place" is whether the file is
rewritten in place (or by rename) while running. Owner is `0:0` unless stated.

| # | Path | Written by | Size | Travels | In place | Referred to by absolute path elsewhere |
| --- | --- | --- | --- | --- | --- | --- |
| 1 | `/var/lib/postgresql/17` (NixOS default `dataDir`; *host*: confirm) | `postgresql.service` (owner 71:71, static); `go-choir-postgresql-roles` writes through the server | 53 GiB | **yes** | yes (WAL, heap) | `postgresql.conf` is a link to the Nix store (the NixOS module remakes it at every start); `postgresql.auto.conf` is data; `pg_tblspc` and `pg_wal` links: *host* (none are made by the repo: no tablespace, no `initdbArgs`, no `wal_directory`); unit `StateDirectory = "postgresql postgresql/17"`; `RequiresMountsFor` |
| 2 | `$GC/platform-artifacts` (tape segments, objects, capture bodies, computer-inputs, `tape-sweep-archive`, `artifact-gc-log`) | `go-choir-corpusd` (`CORPUSD_ARTIFACTS_ROOT`); read by vmctl (`VMCTL_ARTIFACTS_ROOT`, `VMCTL_BASE_BLOB_ROOT`), checkpointd, the off-host backup, `cmd/ledger-witness` | 244 GiB (257.7 GB apparent), 1.30 M files (measured 2026-12-06) | **yes**, except the three rows below | segments are appended; objects are written once | env in `choir-home.nix` (`platformArtifactsDir`); compiled default `internal/platform/config.go` `DefaultArtifactsRoot`; `hostSecretPaths.platformSigningKey` and `.escrowKey` hide two files in it by absolute path; `scripts/off-host-backup.sh` `ART=`. Database rows name files relative to the root (`og_objects.body_ref`): *not* a stored absolute path; the databases were **not** scanned for the string (below) |
| 2a | `platform-artifacts/capture-fts` (full-text index, live SQLite files) | corpusd | *host* | **no, cache** (rebuilt by corpusd's catch-up; the backup excludes it) | yes | the backup's exclude list |
| 2b | `platform-artifacts/signing-key` | corpusd creates it | tiny | **no, secret** | no | `PLATFORM_SIGNING_KEY_PATH` default is `<root>/signing-key`; `hostSecretPaths.platformSigningKey` |
| 2c | `platform-artifacts/key-escrow-key` and `key-escrow-key.sealed` | the escrow activation script and corpusd (the KEK is `secrets/key-escrow-kek`) | tiny | **no, secret** | no | `CHOIR_KEY_ESCROW_KEY_PATH` (`escrowKeyPath`), `hostSecretPaths.escrowKey`, the activation's message text. The design says three key files; the repository names two here; *host*: the third |
| 3 | `$GC/auth` (`auth.db` + `-wal` + `-shm`, `account-deletion-ledger.jsonl`) | `go-choir-auth`; `go-choir-proxy` (`ReadWritePaths`); vmctl reads it (`extraReadOnlyPaths`, `VMCTL_RETENTION_AUTH_DB_PATH`); `cmd/maildctl` and `cmd/demo-account` default to it | about 1 GiB with mail | **yes** | yes (SQLite WAL) | `AUTH_DB_PATH`, `PROXY_AUTH_DB_PATH`, `VMCTL_RETENTION_AUTH_DB_PATH` in `choir-home.nix`; tmpfiles `z` rules on the three files; the gateway's `InaccessiblePaths`; the backup's sqlite capture |
| 4 | `$GC/mail` (`mail.db`, `raw/`, `attachments/`) | `go-choir-maild` | within the 1 GiB | **yes** | yes | `MAILD_DB_PATH`, `MAILD_STORAGE_ROOT`, `mailDir`, `hostSecretPaths.mail`, tmpfiles, `cmd/maildctl` constants |
| 5 | `$GC/gateway/` (`jev-transport-receipts.jsonl`, `search-health.db`, `inference-attempts.jsonl` and its `.writers` sidecar) | `go-choir-gateway` | attempt journal capped at 512 MiB plus 8 MiB for the sidecar | **yes** | appended / SQLite | **compiled in, no setting for the receipts**: `internal/gateway/jev.go` default `/var/lib/go-choir/gateway/jev-transport-receipts.jsonl` (`GATEWAY_JEV_RECEIPT_PATH` overrides); `CHOIR_SEARCH_HEALTH_PATH` overrides the other. The unit sets neither, so both live at the compiled default |
| 6 | `$GC/gateway-identities.json`, `anthropic-relay-spend.json`, `paid-spend.json` | gateway | small | **yes** | **by rename**, running | `GATEWAY_IDENTITY_STORE_PATH`, `GATEWAY_ANTHROPIC_RELAY_SPEND_FILE`, `GATEWAY_PAID_SPEND_FILE`; `hostSecretPaths.gatewayIdentities` hides the identities file from other units by absolute path and by inode (rename defeats a file bind: the design's note); the backup includes it |
| 7 | `$GC/codex-auth.json` (the ChatGPT token set) | gateway | tiny | **no, secret**, and the one that must be re-copied at the switch (a refresh token used after a copy invalidates it: planned-switch 4.3) | **by rename**, running | `CHATGPT_AUTH_PATH` in `gateway-provider.env`; `hostSecretPaths.codexAuth`; the backup excludes it by name |
| 8 | `$GC/front-importance/scores.json` | `go-choir-front-importance` (timer); corpusd reads | tiny | **yes** | by rename | `FRONT_IMPORTANCE_SCORES_PATH`, `CORPUSD_FRONT_IMPORTANCE_PATH`; compiled defaults in `internal/platform/config.go` and `internal/frontimportance/scorer.go` |
| 9 | `$GC/vm-state/` records at its root: `ownerships.json`, `recovery-conditions.json`, `ring-walk.json`, `ring-walk-history.jsonl`, `deploy-refresh-pending.json`, `host-ops-state.json`, `retention-manifest.jsonl`, the snapshot vault's roots file; and `receipts/` (`destructive.jsonl`), `cold-moves/` | `go-choir-vmctl` | megabytes | **yes** | rewritten by rename / appended | `VM_STATE_DIR`; `VMCTL_OWNERSHIP_PATH`'s *directory* decides the conditions, ring-walk, pending-refresh and cold-move paths (`cmd/vmctl/main.go`, `cold_move.go`); the receipts, host-ops state, retention manifest and vault roots follow `VM_STATE_DIR` with no setting of their own; compiled defaults `/var/lib/go-choir/vm-state` in `internal/vmmanager/manager.go`, `internal/vmctl/{cold_recover,pressure_reclaim,retention_prune,pulse}.go`; `scripts/off-host-backup.sh` reads `$VM_STATE/ownerships.json` (72 references to `vm-state` in the repository). Ownership rows may name VM directories: *host* check below |
| 10 | `$GC/vm-state/<vm-id>/` (`data.img`, snapshots, `persist/`, `credential.img`, console log, `fc-config.json`), `.jail`, `.data-image-templates` | vmctl, Firecracker, the jailer | hundreds of GiB | **no**: the computers' images are not state (design: "images and jail stay out"); a computer rebuilds from its tape | yes (disk images) | `VM_STATE_DIR`; images are reflink-cloned for the backup; **VM images and `data.img` are the files most likely to be `chattr +C`: *host* check**. Nothing in the repository sets it |
| 11 | `$GC/guest*/`, `guest-releases`, `guest-bases`, `guest-tools`, `guest-layered`, `services/`, `builder/` | activation scripts, vmctl, deploy | large | **no**, rebuilt by the deploy | – | `VM_GUEST_*`, `serviceExec` pointers `services/<name>/bin/<name>` |
| 12 | `$GC/secrets/` (internal token, issuer token, owner-act pair, home instruction and forwarding pairs, escrow KEK, `pg-app-password`, delegate token), `auth-signing/` (+ `demo/`), `unit-env/`, `*.env` files, `secrets/tunnel`, `secrets/offhost-backup`, `site/` (site key, a site only) | activation scripts (they **make** missing keys: the HAZARD list in `choir-home.nix`), `go-choir-postgresql-roles` (makes `pg-app-password` if missing), tunnel key unit | KiB | **no, secret** (design 4.3); `secrets/tunnel`, `secrets/offhost-backup` **no, identity** | mostly no | `hostSecretPaths` (the whole confinement of the units depends on these absolute paths, `InaccessiblePaths`); compiled-in: `internal/auth/demo_account.go` (`/var/lib/go-choir/auth-signing/demo/...`), `cmd/demo-account` token path |
| 13 | `$GC/offhost-backup/` (status, restic cache, staging) | the backup units (`StateDirectory = go-choir/offhost-backup`) | cache + up to 45 GiB staging | **no, host-local** | yes | `OFFHOST_STATE_DIR`; the staging holds database dumps while a run lasts |
| 14 | `$GC/host-build/`, `growth-meter/`, `alerts/`, `cold-move-stuck/`, `site-computer-unsure/`, `host-room/computer-owners.json`, `runtime/`, `snapshot-vault*` (not imported) | corpusd's host build, the meter timers, host-alert units, vmctl | MiB to GiB | **no, cache / host-local** | various | `CORPUSD_HOST_BUILD_STATE_DIR`, `GROWTH_DIR`, `roomOwnersPath` |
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

So the state trees need **no uid declarations**. The command that confirms the
live numbers is in the host (`stat` over the state trees).

## B2-1: one named setting per state path (orange; no behavior change)

What it does: every path of the trees that were to move is named by one setting, and its
value is written in one place, so a layout change would change values and not code.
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

**What B2-1 does not change** (named so no later change assumes it): the `StateDirectory =
"go-choir/<name>"` lines (relative to `/var/lib`; a layout change would replace them in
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
