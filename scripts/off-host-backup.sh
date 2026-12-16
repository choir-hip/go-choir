#!/usr/bin/env bash
# Off-host backup client for Node B (the node-a stopgap).
#
# Design and ruling: docs/problems/no-off-host-backup-2026-10-20.md
# (owner-notes-2026-10-14 section 27 item 17). Everything is encrypted by
# restic on this host with a repository password that never leaves it; the
# remote (node-a) holds ciphertext only, behind an append-only rest-server
# reached through a restricted SSH port forward.
#
# Usage:
#   off-host-backup.sh keygen      owner, interactive: create the secrets once
#   off-host-backup.sh init        owner: create the two restic repositories
#   off-host-backup.sh plan        print what would be backed up; no network
#   off-host-backup.sh backup      the daily run (systemd service)
#   off-host-backup.sh verify      weekly: restic check of a rotating subset
#   off-host-backup.sh freshness   every 6 h: fail if the backup is stale
#   off-host-backup.sh archive TAG PATH...   tape-cleanup archive (never pruned)
#   off-host-backup.sh prune-keygen   owner, once: the prune window's SSH key and
#                                  delete password; prints what node-a needs
#   off-host-backup.sh prune       weekly: forget all but the last 2 snapshot sets,
#                                  then restic prune, through node-a's prune server
#
# Exit status: 0 ok; 1 failed or stale; 2 usage; 3 partial (everything that
# could be uploaded was, but an item was skipped or unreadable); 4 disk guard;
# 5 a tool the subcommand needs is not on PATH (nothing was done).
#
# Credentials: files named restic-password, rest-password, ssh-key, known-hosts
# and (for backup) pg-app-password come from $CREDENTIALS_DIRECTORY
# (systemd LoadCredential=) or, for an owner-run shell, from
# $OFFHOST_SECRETS_DIR (pg-app-password: $ROOT/secrets/pg-app-password, the
# file the host's services read). They reach tools only through files and
# environment variables, never argv; nothing secret is echoed. There is no
# `set -x`. The PostgreSQL password reaches pg_dump only through a PGPASSFILE
# of mode 0600 that exists for the dumps and no longer.
set -u
set -o pipefail

ROOT="${OFFHOST_DATA_ROOT:-/var/lib/go-choir}"
STATE="${OFFHOST_STATE_DIR:-$ROOT/offhost-backup}"
SECRETS_DIR="${OFFHOST_SECRETS_DIR:-$ROOT/secrets/offhost-backup}"
# PostgreSQL (data system cutover, phase 2 item I7): one pg_dump per database
# into $STAGING/pg before restic runs. The role and databases are those of
# nix/postgresql.nix. The dump level is gzip inside the custom format. It is
# 0: a gzip stream differs from the first changed byte on, so the 2.5 GB
# control dump re-uploaded whole every night (108 GB added on 2026-10-31).
# Uncompressed, restic's content-defined chunks match night to night and the
# repository (format v2, RESTIC_COMPRESSION=auto) compresses what is new.
# Price: staging holds the raw dumps, about 12-17 GB for control (18.7 GB
# database) and graph (2.5 GB) at 2026-10-31, an estimate; MIN_FREE_GIB covers it.
PG_DATABASES="${OFFHOST_PG_DATABASES:-control graph}"; PG_DATABASES="${PG_DATABASES//,/ }"
PG_CONTROL_DB="${OFFHOST_PG_CONTROL_DB:-control}"
PG_HOST="${OFFHOST_PG_HOST:-127.0.0.1}"
PG_PORT="${OFFHOST_PG_PORT:-5432}"
PG_USER="${OFFHOST_PG_USER:-choir}"
PG_COMPRESS="${OFFHOST_PG_COMPRESS:-0}"
PG_PW_FILE="${OFFHOST_PG_PASSWORD_FILE:-$ROOT/secrets/pg-app-password}"
PGBACKREST_CONF="${OFFHOST_PGBACKREST_CONF:-/run/choir-pgbackrest/pgbackrest.conf}"
PGBACKREST_STANZA="${OFFHOST_PGBACKREST_STANZA:-choir}"
PGBACKREST_MAX_AGE_HOURS="${OFFHOST_PGBACKREST_MAX_AGE_HOURS:-36}"
SITE_ID="${OFFHOST_SITE_ID:-}"
# Where each state tree is. The unit passes these from nix/choir-home-paths.nix (the one
# place their values are written: docs/reference/HOME-STATE-LAYOUT.md); a root shell
# without them gets the places they have always been.
ART="${OFFHOST_ARTIFACTS_DIR:-$ROOT/platform-artifacts}"
KEY_DIR="${OFFHOST_KEY_DIR:-$ART}"             # signing-key, key-escrow-key and its .sealed copy
AUTH_DIR="${OFFHOST_AUTH_DIR:-$ROOT/auth}"
MAIL_DIR="${OFFHOST_MAIL_DIR:-$ROOT/mail}"
GATEWAY_FILES_DIR="${OFFHOST_GATEWAY_FILES_DIR:-$ROOT}"   # gateway-identities.json
VM_STATE="$ROOT/vm-state"                        # the computers' images (not state)
RECORDS="${OFFHOST_RECORDS_DIR:-${VMCTL_RECORDS_DIR:-$VM_STATE}}"   # ownerships.json: the controller's records
# Computers whose guest data.img is cloned into the run, comma or space
# separated, or "auto" (dynamic per-host placement discovery for OFFHOST_SITE_ID).
# Empty with OFFHOST_SITE_ID set also runs dynamic discovery; empty without
# OFFHOST_SITE_ID selects every regular local computer image (legacy mode).
IMAGE_COMPUTERS="${OFFHOST_IMAGE_COMPUTERS:-}"; IMAGE_COMPUTERS="${IMAGE_COMPUTERS//,/ }"
if [ "$IMAGE_COMPUTERS" = auto ] || { [ -z "$IMAGE_COMPUTERS" ] && [ -n "$SITE_ID" ]; }; then
  IMAGE_MODE=auto
  EFFECTIVE_SITE_ID="${SITE_ID:-node-b}"
elif [ -z "$IMAGE_COMPUTERS" ]; then
  IMAGE_MODE=all-local
  EFFECTIVE_SITE_ID=""
else
  IMAGE_MODE=explicit
  EFFECTIVE_SITE_ID=""
fi

NODE_A_HOST="${OFFHOST_HOST:-}"
NODE_A_SSH_PORT="${OFFHOST_SSH_PORT:-22}"
NODE_A_SSH_USER="${OFFHOST_SSH_USER:-choir-backup}"
REMOTE_REST_PORT="${OFFHOST_REMOTE_REST_PORT:-8000}"
LOCAL_PORT="${OFFHOST_LOCAL_PORT:-18000}"
REST_USER="${OFFHOST_REST_USER:-nodeb}"
QUOTA_GIB="${OFFHOST_QUOTA_GIB:-450}"
UPLOAD_LIMIT_KIB="${OFFHOST_UPLOAD_LIMIT_KIB:-25000}" # about 200 Mbit/s; 0 = unlimited
MIN_FREE_GIB="${OFFHOST_MIN_FREE_GIB:-40}"
MAX_AGE_HOURS="${OFFHOST_MAX_AGE_HOURS:-36}"
MAX_VERIFY_AGE_HOURS="${OFFHOST_MAX_VERIFY_AGE_HOURS:-240}"
RESTIC_HOST_TAG="go-choir-b"
# The weekly prune (owner, 2026-10-31: one solid backup, keep the last 2
# daily snapshot sets). It reaches node-a's separate, non-append-only
# rest-server (services.choirBackupTarget.prune: user choir-backup-prune,
# port 8001, started by a node-a timer for a window) with its own SSH key and
# its own delete password; the daily credentials stay append-only.
PRUNE_SSH_USER="${OFFHOST_PRUNE_SSH_USER:-choir-backup-prune}"
PRUNE_REMOTE_PORT="${OFFHOST_PRUNE_REMOTE_REST_PORT:-8001}"
PRUNE_LOCAL_PORT="${OFFHOST_PRUNE_LOCAL_PORT:-18001}"
PRUNE_KEEP="${OFFHOST_PRUNE_KEEP:-2}"
PRUNE_WAIT_SECONDS="${OFFHOST_PRUNE_WAIT_SECONDS:-300}"
MAX_PRUNE_AGE_HOURS="${OFFHOST_MAX_PRUNE_AGE_HOURS:-240}"
SSH_KEY_CRED=ssh-key
REST_PW_CRED=rest-password

STATUS="$STATE/status.json"
STAGING="$STATE/staging"
PG_DIR="$STAGING/pg"
RUN_ID="$(date -u +%Y%m%dT%H%M%SZ)"
now() { date -u +%s; }
log() { printf '%s offhost-backup: %s\n' "$(date -u +%FT%TZ)" "$*"; }
err() { printf '%s offhost-backup: ERROR: %s\n' "$(date -u +%FT%TZ)" "$*" >&2; }

cred() { # path of credential file $1
  if [ -n "${CREDENTIALS_DIRECTORY:-}" ] && [ -r "$CREDENTIALS_DIRECTORY/$1" ]; then
    printf '%s/%s' "$CREDENTIALS_DIRECTORY" "$1"
  elif [ "$1" = pg-app-password ]; then
    printf '%s' "$PG_PW_FILE"
  else
    printf '%s/%s' "$SECRETS_DIR" "$1"
  fi
}

# ---- tools -------------------------------------------------------------
# The systemd units carry every tool on PATH (offHostBackupEnv in
# nix/node-b.nix); a root shell on Node B does not. Each subcommand checks
# the tools it uses before it touches anything, so a hand run refuses
# instead of ending partial an hour later (problem record section 13 item 5).
NIX_SHELL_LINE="nix-shell -p restic jq openssh sqlite postgresql apacheHttpd util-linux --run '...'"
need() { # tools...
  local t missing=()
  for t in "$@"; do command -v "$t" >/dev/null 2>&1 || missing+=("$t"); done
  [ "${#missing[@]}" = 0 ] && return 0
  err "not on PATH: ${missing[*]}; nothing was done. On Node B run it under: $NIX_SHELL_LINE"
  return 5
}

# ---- status file ------------------------------------------------------
# The daily backup and the weekly verify are separate units and can overlap,
# so every write is a read-modify-write under a lock beside the file, held
# only for the merge (never across restic), through a temp of its own. The
# wait has no timeout: the holder runs one jq on a small file, and the
# unit's TimeoutStartSec bounds a stuck one. With flock present a write is
# never unlocked.
status_merge() { # JSON object on stdin merged into status.json atomically
  install -d -m 0700 "$STATE"
  local new
  new="$(cat)" # read before the pipeline: its stages do not share this stdin
  if command -v flock >/dev/null 2>&1; then
    ( flock 9 || { err "could not take the status.json lock; status not written"; exit 1; }
      # Temps left by a writer killed mid-merge (SIGKILL runs no cleanup).
      find "$STATE" -maxdepth 1 -name "$(basename "$STATUS").??????" -mmin +60 -delete 2>/dev/null
      status_write "$new" ) 9>>"$STATUS.lock"
  else
    err "flock (util-linux) is not on PATH: status.json is written unlocked, and a backup and a verify that overlap can lose each other's marks"
    status_write "$new"
  fi
}
status_write() { # $1 JSON object
  local cur="{}" tmp
  [ -s "$STATUS" ] && cur="$(cat "$STATUS")"
  tmp="$(mktemp "$STATUS.XXXXXX")" || return 1
  if printf '%s' "$cur" | jq -c --argjson new "$1" '. * $new' > "$tmp" && mv "$tmp" "$STATUS"; then
    return 0
  fi
  rm -f "$tmp"; return 1
}

# ---- attempt marks -----------------------------------------------------
# A run is marked running after its tool preflight and before the disk
# guard, the tunnel or any restic call, and every way out of it
# leaves a result: the normal paths write theirs, the EXIT trap turns a
# running mark of this run into failed (a signal, or set -u), and a SIGKILL
# of bash itself leaves running, which the freshness check reads against
# the recorded pid. With no swap a cgroup OOM kill is a designed failure,
# so it must read as one (problem record offhost-backup-reads-terabytes-
# and-needs-swap-2026-10-22, review round 2).
ATTEMPT_KIND="" # attempt (the daily backup) or verify
SIGNALLED=""
attempt_start() { # $1 attempt|verify; extra JSON fields may follow in $2
  ATTEMPT_KIND="$1"
  trap 'SIGNALLED=TERM; exit 143' TERM
  trap 'SIGNALLED=INT; exit 130' INT
  trap 'SIGNALLED=HUP; exit 129' HUP
  status_merge <<EOF
{"last_${1}_result":"running","last_${1}_run":"$RUN_ID","last_${1}_pid":$$,"last_${1}_cause":""${2:+,$2}}
EOF
}
attempt_end() { # $1 result, $2 cause (may be empty)
  [ -n "$ATTEMPT_KIND" ] || return 0
  local cause; cause="$(printf '%s' "${2:-}" | jq -R .)"
  status_merge <<EOF
{"last_${ATTEMPT_KIND}_result":"$1","last_${ATTEMPT_KIND}_cause":$cause}
EOF
}
attempt_interrupted() { # EXIT trap: a running mark of this run becomes failed
  [ -n "$ATTEMPT_KIND" ] && [ -s "$STATUS" ] || return 0
  local k="$ATTEMPT_KIND" cur run
  cur="$(jq -r --arg k "last_${k}_result" '.[$k] // ""' "$STATUS" 2>/dev/null)"
  run="$(jq -r --arg k "last_${k}_run" '.[$k] // ""' "$STATUS" 2>/dev/null)"
  [ "$cur" = running ] && [ "$run" = "$RUN_ID" ] || return 0
  attempt_end failed "interrupted${SIGNALLED:+ by SIG$SIGNALLED} before a result was written"
}
exit_cause() { # $1 exit status of a tool, $2 tool name
  if [ "$1" -gt 128 ]; then
    printf '%s killed by signal %s%s' "$2" "$(( $1 - 128 ))" "$([ "$1" = 137 ] && echo ' (KILL: a cgroup OOM kill sends this)')"
  else
    printf '%s exit %s' "$2" "$1"
  fi
}

# ---- the set of paths -------------------------------------------------
PATHS=()
SKIPPED=()
REQUIRED_MISSING=0
add_path() { # $1 path, $2 required|optional
  if [ -e "$1" ]; then
    PATHS+=("$1")
  else
    SKIPPED+=("$1")
    [ "${2:-optional}" = required ] && REQUIRED_MISSING=1
  fi
}
EXCLUDES=(
  "$ART/sha256/projection-base"   # 47 GB, rebuilt from the tape; retired at the cutover, excluded until the old data is deleted
  "$ART/checkpoint-scratch"       # regenerable scratch
  "$ART/capture-fts"              # the captured pages' full-text index: derived, rebuilt by corpusd's catch-up, and live SQLite files
  "$ART/cold-cache"               # regenerable S3 cold-tier read-through cache
  "$ROOT/secrets/offhost-backup"  # holds this backup's own key
  "key-escrow-kek*"                # opens the sealed escrow key; the owner keeps it offline (FP9)
  "gateway-provider.env"           # every provider API key, plaintext; re-provisioned by hand after a restore (PR-13)
  "codex-auth.json"                # the ChatGPT OAuth token set, same (PR-13)
  "$MAIL_DIR/mail.db"            # captured consistently via sqlite3 .backup
  "$MAIL_DIR/mail.db-wal"
  "$MAIL_DIR/mail.db-shm"
)
# The escrow KEK the units actually load (finding B3): the source file of a
# key-escrow-kek* credential and an absolute CHOIR_KEY_ESCROW_KEK_PATH, read
# from the units, are excluded whatever their file names. The name pattern
# above covers the documented layout; this covers the configured one. A
# host without systemctl adds nothing (development).
KEK_UNITS="${OFFHOST_KEK_UNITS:-go-choir-corpusd.service go-choir-checkpointd.service}"
kek_sources() { # prints one path per line
  command -v systemctl >/dev/null 2>&1 || return 0
  local unit line tok
  for unit in $KEK_UNITS; do
    systemctl show -p LoadCredential -p LoadCredentialEncrypted -p Environment "$unit" 2>/dev/null |
    while IFS= read -r line; do
      case "$line" in
        LoadCredential=key-escrow-kek*:/*|LoadCredentialEncrypted=key-escrow-kek*:/*)
          printf '%s\n' "${line#*:}" ;;
        Environment=*)
          for tok in ${line#Environment=}; do
            case "$tok" in CHOIR_KEY_ESCROW_KEK_PATH=/*) printf '%s\n' "${tok#*=}" ;; esac
          done ;;
      esac
    done
  done
}

resolve_paths() {
  PATHS=(); SKIPPED=(); REQUIRED_MISSING=0
  local kek
  while IFS= read -r kek; do
    [ -n "$kek" ] && EXCLUDES+=("$kek")
  done < <(kek_sources)
  add_path "$ART" required
  add_path "$ROOT/secrets" required
  add_path "$ROOT/auth-signing" optional
  # gateway-provider.env and codex-auth.json are excluded by name (PR-13).
  add_path "$ROOT/maild.env" optional
  add_path "$ROOT/searxng.env" optional
  add_path "$GATEWAY_FILES_DIR/gateway-identities.json" optional
  # deploy.env, corpus-dsn.env, corpusd-retrieval.env and
  # sandbox-gateway-token.env (nix/node-b.nix unitEnvDir); the links left at
  # their old paths hold nothing.
  add_path "$ROOT/unit-env" optional
  add_path "$MAIL_DIR" optional
  add_path "$ROOT/files" optional
  add_path "$RECORDS/ownerships.json" optional
  # the key files, once they are not inside the file store that is already backed up whole
  if [ "$KEY_DIR" != "$ART" ]; then
    add_path "$KEY_DIR/signing-key" optional
    add_path "$KEY_DIR/key-escrow-key" optional
    add_path "$KEY_DIR/key-escrow-key.sealed" optional
  fi
  add_path "$STAGING" optional # PostgreSQL dumps, sqlite copies, reflink image clones, manifest
}

# ---- guest images ------------------------------------------------------
IMAGES=()
IMAGE_MISSING=()
IMAGE_ERR=""
# A computer whose data.img is in the run needs no copy of its snapshot
# chunks: the image is the newer whole state. file-cas-chunks/<computer>
# holds that computer's snapshots and its synced Files, both on the image.
# The paper's snapshots added most of the 109 GB the run took on 2026-10-31
# (owner, 2026-10-31: keep snapshots out of the nightly backup). A named
# computer whose image is missing keeps its chunks in the run.
IMAGED_EXCLUDES=()
add_imaged_exclude() { # $1 computer_id
  local p="$ART/sha256/file-cas-chunks/$1" ex
  for ex in "${IMAGED_EXCLUDES[@]:-}"; do
    [ "$ex" = "$p" ] && return 0
  done
  IMAGED_EXCLUDES+=("$p")
}
pg_query_placements() { # $1 site_id -> prints "computer_id<TAB>state" (one per line); returns 0 iff query succeeded
  local site="$1" pwfile pgpass="" pw rc out errfile err_msg
  case "$site" in ""|*[!A-Za-z0-9_.-]*) return 1 ;; esac
  command -v psql >/dev/null 2>&1 || return 1
  local rundir="${TMPDIR:-/tmp}"
  if [ -w "$STATE/run" ] || install -d -m 0700 "$STATE/run" 2>/dev/null; then
    rundir="$STATE/run"
  fi
  errfile="$(mktemp "$rundir/psql-placements.XXXXXX" 2>/dev/null)" || errfile=""
  pwfile="$(cred pg-app-password)"
  if [ -r "$pwfile" ]; then
    pgpass="$(mktemp "$rundir/pgpass.XXXXXX" 2>/dev/null)" || pgpass=""
    if [ -n "$pgpass" ]; then
      chmod 0600 "$pgpass"
      pw="$(cat "$pwfile")"
      pw="${pw//\\/\\\\}"; pw="${pw//:/\\:}"
      printf '%s:%s:*:%s:%s\n' "$PG_HOST" "$PG_PORT" "$PG_USER" "$pw" > "$pgpass"
      pw=""
    fi
  fi
  local sql="SELECT computer_id, state FROM placements WHERE site_id = '$site' AND state IN ('placed', 'moving') AND computer_id LIKE 'computer-%' ORDER BY computer_id"
  if [ -n "$pgpass" ]; then
    out="$(PGPASSFILE="$pgpass" PGCONNECT_TIMEOUT=5 PGOPTIONS="-c statement_timeout=15000" psql -w -X -At -F $'\t' -h "$PG_HOST" -p "$PG_PORT" -U "$PG_USER" -d "$PG_CONTROL_DB" -c "$sql" 2>"${errfile:-/dev/null}")"
    rc=$?
    rm -f "$pgpass"
  else
    out="$(PGCONNECT_TIMEOUT=5 PGOPTIONS="-c statement_timeout=15000" psql -w -X -At -F $'\t' -h "$PG_HOST" -p "$PG_PORT" -U "$PG_USER" -d "$PG_CONTROL_DB" -c "$sql" 2>"${errfile:-/dev/null}")"
    rc=$?
  fi
  if [ "$rc" -ne 0 ]; then
    err_msg=""
    [ -n "$errfile" ] && [ -r "$errfile" ] && err_msg="$(head -c 200 "$errfile" | tr '\n' ' ')"
    [ -n "$errfile" ] && rm -f "$errfile"
    log "placements query failed (exit $rc${err_msg:+: $err_msg}); falling back to local data.img scan"
    return 1
  fi
  [ -n "$errfile" ] && rm -f "$errfile"
  printf '%s\n' "$out" | grep -E '^computer-[^[:space:]/]+([[:space:]]+(placed|moving))?$' || true
  return 0
}
select_computers_from_ownerships() { # $1 space/newline-separated computer_ids
  local targets="$1" vms c found cid vm rc
  [ -n "$targets" ] || return 0
  if ! vms="$(jq -r '.ownerships[] | [.computer_id, .vm_id] | @tsv' "$RECORDS/ownerships.json" 2>/dev/null)"; then
    IMAGE_ERR="$RECORDS/ownerships.json is unreadable; no guest image selected"
    for c in $targets; do IMAGE_MISSING+=("$c"); done
    return 1
  fi
  for c in $targets; do
    found=0
    while IFS=$'\t' read -r cid vm; do
      [ "$cid" = "$c" ] || continue
      case "$vm" in ""|*/*|.*) continue ;; esac
      is_service_vm "$vm"; rc=$?
      [ "$rc" != 2 ] || { select_fail "VM id '$vm' is both a service's disk and a computer in ownerships.json"; return 1; }
      [ "$rc" != 0 ] || continue
      if [ -f "$VM_STATE/$vm/data.img" ] && [ -r "$VM_STATE/$vm/data.img" ]; then
        IMAGES+=("$VM_STATE/$vm/data.img"); found=1
      fi
    done <<<"$vms"
    if [ "$found" = 1 ]; then
      add_imaged_exclude "$c"
    else
      IMAGE_MISSING+=("$c")
    fi
  done
  [ "${#IMAGE_MISSING[@]}" = 0 ]
}
select_images() { # fills IMAGES (data.img paths), IMAGE_MISSING, IMAGE_ERR, IMAGED_EXCLUDES
  IMAGES=(); IMAGE_MISSING=(); IMAGE_ERR=""; IMAGED_EXCLUDES=()
  local src c vm found vms sf svc bad rc placed
  # A service VM's disk is a cache and is never backed up (service VM plan
  # F16). The rule is ASYMMETRIC: backing up a cache only wastes space, skipping
  # a computer loses data. So an image is skipped only for a COHERENT service
  # record (kind service, vm_id == key == service-<name>, computer_id ==
  # service:<name>), for a null record under a "service-" key, or for a
  # "service-" directory name (no computer can have one). Everything else that
  # looks like a service (a record of any other shape, a service VM id or
  # principal under a different key, a vms that is not an object, a file that is
  # not one JSON object, an unreadable file, no jq) is an ERROR that names it and
  # fails the run in both branches with nothing selected. And no VM id that
  # ownerships.json names as a computer is ever skipped: that too is an error.
  # (This is the shell's own, simpler rule; the home guard's is vmctl.ServiceTraces.)
  SERVICE_VMS=""; OWNED_VMS=""; local TAB; TAB="$(printf '\t')"
  select_fail() { # message
    IMAGES=(); IMAGE_ERR="$1; no guest image selected"
    if [ "$IMAGE_MODE" = explicit ]; then
      for c in $IMAGE_COMPUTERS; do IMAGE_MISSING+=("$c"); done
    fi
    return 1
  }
  for sf in "$RECORDS/host-ops-state.json" "$RECORDS/.site-instructions.json" "$RECORDS/ownerships.json"; do
    [ -e "$sf" ] || continue
    command -v jq >/dev/null 2>&1 || { select_fail "jq is not on PATH, so $sf cannot be read"; return 1; }
  done
  for sf in "$RECORDS/host-ops-state.json" "$RECORDS/.site-instructions.json"; do
    [ -e "$sf" ] || continue
    if ! svc="$(jq -rs 'def lc: ascii_downcase;
      if length != 1 or (.[0] | type) != "object" then error("not one JSON object")
      elif (.[0].vms != null and (.[0].vms | type) != "object") then error("vms is not an object")
      elif ((.[0].vms // {}) | to_entries | any(.value != null and (.value | type) != "object")) then error("a record is not an object")
      else (.[0].vms // {}) | to_entries[]
        | . as $e | ($e.key) as $k | ($e.value) as $v
        | if $v == null then (if ($k | lc | startswith("service-")) then "S\t" + $k else empty end)
          elif ($v.kind == "service" and $v.vm_id == $k and ($k | startswith("service-")) and ($k | length) > 8
                and $v.computer_id == ("service:" + ($k | ltrimstr("service-")))) then "S\t" + $k
          elif (($k | lc | startswith("service-")) or (($v.kind // "") | lc) == "service"
                or (($v.vm_id // "") | lc | startswith("service-")) or (($v.computer_id // "") | lc | startswith("service:"))) then "B\t" + $k
          else empty end
      end' "$sf" 2>/dev/null)"; then
      select_fail "$sf is unreadable or not a host state"; return 1
    fi
    bad="$(printf '%s\n' "$svc" | sed -n "s/^B${TAB}//p" | head -1)"
    if [ -n "$bad" ]; then
      select_fail "$sf holds a service record that is not coherent (key '$bad'): it would hide a disk"; return 1
    fi
    SERVICE_VMS="$SERVICE_VMS
$(printf '%s\n' "$svc" | sed -n "s/^S${TAB}//p")"
  done
  if [ -e "$RECORDS/ownerships.json" ]; then
    if ! OWNED_VMS="$(jq -r '.ownerships[]? | .vm_id // empty' "$RECORDS/ownerships.json" 2>/dev/null)"; then
      if [ "$IMAGE_MODE" != explicit ]; then select_fail "$RECORDS/ownerships.json is unreadable"; return 1; fi
      # a named run reports it below, as before
      OWNED_VMS=""
    fi
  fi
  is_service_vm() { # a VM id: skip it? 0 yes. An owned computer is never skipped (returns 2).
    local hit=1
    case "$(printf '%s' "$1" | tr '[:upper:]' '[:lower:]')" in service-*) hit=0 ;; esac
    [ "$hit" = 0 ] || { printf '%s\n' "$SERVICE_VMS" | grep -Fxq -- "$1" && hit=0; }
    if [ "$hit" = 0 ] && printf '%s\n' "$OWNED_VMS" | grep -Fxq -- "$1"; then return 2; fi
    return "$hit"
  }
  while IFS= read -r vm; do
    [ -n "$vm" ] || continue
    is_service_vm "$vm"; rc=$?
    [ "$rc" != 2 ] || { select_fail "VM id '$vm' is both a service's disk and a computer in ownerships.json"; return 1; }
  done <<<"$OWNED_VMS"
  if [ "$IMAGE_MODE" = all-local ]; then
    for src in "$VM_STATE"/*/data.img; do
      vm="$(basename "$(dirname "$src")")"
      is_service_vm "$vm"; rc=$?
      [ "$rc" != 2 ] || { select_fail "VM id '$vm' is both a service's disk and a computer in ownerships.json"; return 1; }
      [ "$rc" != 0 ] || continue
      [ -f "$src" ] && IMAGES+=("$src")
    done
    return 0
  fi
  if [ "$IMAGE_MODE" = auto ]; then
    if placed="$(pg_query_placements "$EFFECTIVE_SITE_ID")"; then
      local placed_ids="" moving_ids=() row_cid row_st local_regular=0
      while IFS=$'\t' read -r row_cid row_st; do
        [ -n "$row_cid" ] || continue
        if [ "$row_st" = "moving" ]; then
          moving_ids+=("$row_cid")
        else
          placed_ids="${placed_ids:+$placed_ids
}$row_cid"
        fi
      done <<<"$placed"
      if [ -z "$placed_ids" ] && [ "${#moving_ids[@]}" -eq 0 ]; then
        for src in "$VM_STATE"/*/data.img; do
          [ -f "$src" ] || continue
          vm="$(basename "$(dirname "$src")")"
          is_service_vm "$vm"; rc=$?
          [ "$rc" != 2 ] || { select_fail "VM id '$vm' is both a service's disk and a computer in ownerships.json"; return 1; }
          [ "$rc" != 0 ] || continue
          local_regular=$((local_regular + 1))
        done
        if [ "$local_regular" -gt 0 ]; then
          select_fail "placements returned 0 computers for site '$EFFECTIVE_SITE_ID' but $local_regular local data.img file(s) exist"
          return 1
        fi
        log "placements returned 0 computers for site '$EFFECTIVE_SITE_ID' and 0 local regular data.img files exist"
        return 0
      fi
      rc=0
      if [ -n "$placed_ids" ]; then
        select_computers_from_ownerships "$placed_ids" || rc=1
      fi
      if [ "${#moving_ids[@]}" -gt 0 ]; then
        for c in "${moving_ids[@]}"; do IMAGE_MISSING+=("$c"); done
        IMAGE_ERR="${IMAGE_ERR:+$IMAGE_ERR; }computer(s) in moving state on site '$EFFECTIVE_SITE_ID': ${moving_ids[*]}"
        rc=1
      fi
      return "$rc"
    fi
    vms=""
    if [ -e "$RECORDS/ownerships.json" ]; then
      if ! vms="$(jq -r '.ownerships[]? | [.computer_id, .vm_id] | @tsv' "$RECORDS/ownerships.json" 2>/dev/null)"; then
        select_fail "$RECORDS/ownerships.json is unreadable"; return 1
      fi
    fi
    local cid own_vm
    for src in "$VM_STATE"/*/data.img; do
      vm="$(basename "$(dirname "$src")")"
      is_service_vm "$vm"; rc=$?
      [ "$rc" != 2 ] || { select_fail "VM id '$vm' is both a service's disk and a computer in ownerships.json"; return 1; }
      [ "$rc" != 0 ] || continue
      if [ -f "$src" ]; then
        IMAGES+=("$src")
        if [ -n "$vms" ]; then
          while IFS=$'\t' read -r cid own_vm; do
            [ "$own_vm" = "$vm" ] && [ -n "$cid" ] && add_imaged_exclude "$cid"
          done <<<"$vms"
        fi
      fi
    done
    return 0
  fi
  select_computers_from_ownerships "$IMAGE_COMPUTERS"
}

# ---- the shards of the flat tape directories ---------------------------
# restic holds a directory's whole tree in memory, and again for the parent
# snapshot's. Three directories under sha256/ are flat and huge (counted on
# Node B 2026-10-31: pin-receipts 5.4M files, computer-event-payload 2.9M,
# computer-event 2.5M, of the 11.1M the run walks): one restic process over
# all of it peaked at 10 GB (MemoryPeak 10G on 2026-10-30 and -31; 7.2 GB
# and a host OOM kill on 2026-10-30 03:08), and the restore drill measures
# 8 GB for the same walk. So the run is several restic invocations: one for
# everything else, then each flat directory in shards by the first character
# of the file name, each shard 1.4M files or fewer. Every shard is its own
# snapshot (tag shard-<dir>-<i>) and follows its own previous one as parent;
# a shard with none yet follows the last full snapshot, which holds the same
# paths. The last shard of a directory takes every name not in the earlier
# classes, so a name that is not hex is never dropped.
#
# Since 2026-11-01 there is nothing to shard: taperepack copied the 10.86M
# loose tape files into the per-computer segments and deleted them
# (docs/archive/definitions/choir-memory-optimization-2026-11-01.ledger.md), and new
# pins write segments. The default is no shards; one restic run walks
# everything. OFFHOST_BIG_DIRS still takes "dir:n ..." if a flat directory
# grows back. The first sharded night (2026-11-01, eight shard snapshots) is
# an incomplete set to prune_select with no shards configured: it is kept
# while newer than the cutoff and forgotten whole after, like a failed run.
BIG_DIRS="${OFFHOST_BIG_DIRS-}"
shard_class() { # $1 shards (2|4) $2 index: the first-character class
  case "$1:$2" in
    2:0) echo 0-7 ;; 2:1) echo 8-f ;;
    4:0) echo 0-3 ;; 4:1) echo 4-7 ;; 4:2) echo 8-b ;; 4:3) echo c-f ;;
  esac
}
shard_excludes() { # $1 directory $2 shards $3 index: one exclude pattern per line
  local j
  if [ "$3" -lt $(( $2 - 1 )) ]; then
    echo "$1/[^$(shard_class "$2" "$3")]*"
  else
    for j in $(seq 0 $(( $2 - 2 ))); do echo "$1/[$(shard_class "$2" "$j")]*"; done
  fi
}
big_dir_excludes() { local e; for e in $BIG_DIRS; do echo "$ART/sha256/${e%%:*}"; done; }

# ---- the tunnel and restic environment ---------------------------------
CTL=""
tunnel_up() {
  install -d -m 0700 "$STATE/run"
  # Test hook: a rest-server already listening on OFFHOST_LOCAL_PORT (the
  # local drill and the harness use it; production never sets this).
  [ "${OFFHOST_NO_TUNNEL:-}" = 1 ] && return 0
  [ -n "$NODE_A_HOST" ] || { err "OFFHOST_HOST is not set"; return 1; }
  CTL="$STATE/run/ssh.ctl"
  ssh -i "$(cred "$SSH_KEY_CRED")" -o IdentitiesOnly=yes -o BatchMode=yes \
    -o UserKnownHostsFile="$(cred known-hosts)" -o StrictHostKeyChecking=yes \
    -o ExitOnForwardFailure=yes -o ServerAliveInterval=30 -o ServerAliveCountMax=6 \
    -o ControlMaster=yes -o ControlPath="$CTL" \
    -p "$NODE_A_SSH_PORT" -f -N \
    -L "127.0.0.1:$LOCAL_PORT:127.0.0.1:$REMOTE_REST_PORT" \
    "$NODE_A_SSH_USER@$NODE_A_HOST" || { err "ssh tunnel to node-a failed"; return 1; }
  local i
  for i in $(seq 1 20); do
    (exec 3<>"/dev/tcp/127.0.0.1/$LOCAL_PORT") 2>/dev/null && return 0
    sleep 1
  done
  err "tunnel is up but 127.0.0.1:$LOCAL_PORT does not answer"
  return 1
}
tunnel_down() {
  [ -n "$CTL" ] && ssh -O exit -o ControlPath="$CTL" "$NODE_A_SSH_USER@$NODE_A_HOST" >/dev/null 2>&1
  CTL=""
}
restic_env() { # $1 = daily | archive
  export RESTIC_PASSWORD_FILE
  RESTIC_PASSWORD_FILE="$(cred restic-password)"
  export RESTIC_REST_USERNAME="$REST_USER"
  RESTIC_REST_PASSWORD="$(cat "$(cred "$REST_PW_CRED")")"; export RESTIC_REST_PASSWORD
  export RESTIC_REPOSITORY="rest:http://127.0.0.1:$LOCAL_PORT/$REST_USER/$1"
  export RESTIC_CACHE_DIR="$STATE/restic-cache"
  export RESTIC_COMPRESSION=auto RESTIC_PACK_SIZE=64 RESTIC_READ_CONCURRENCY=2
  export GOGC=50
}
# The repository's stored bytes, as the sum of the pack sizes the
# rest-server lists (REST API v2). `restic stats --mode raw-data` walks every
# snapshot's trees and held the unit at its memory line (problem doc section
# 13 item 19). The password goes to curl on stdin, never on its command line.
repo_pack_bytes() { # $1 = daily | archive
  printf 'user = "%s:%s"\n' "$REST_USER" "$RESTIC_REST_PASSWORD" |
    curl -fsS --max-time 120 -K - -H 'Accept: application/vnd.x.restic.rest.v2' \
      "http://127.0.0.1:$LOCAL_PORT/$REST_USER/$1/data/" 2>/dev/null |
    jq -r '[.[].size] | add // 0' 2>/dev/null || echo 0
}
# --limit-upload is a global restic flag; there is no environment variable.
R() { if [ "$UPLOAD_LIMIT_KIB" != 0 ]; then restic --limit-upload "$UPLOAD_LIMIT_KIB" "$@"; else restic "$@"; fi; }

# ---- staging: consistent copies of things that cannot be read live ------
# One consistent custom-format dump per database (pg_dump reads one snapshot
# per database; the two are not a snapshot of each other). Each dump is proved
# readable by `pg_restore --list` and its entry count recorded. A dump that
# fails, or whose listing fails or is empty, is removed and counted as failed:
# the run ends partial (status 3), never ok. The password is read from a file
# into a PGPASSFILE (mode 0600, removed before this returns); it is never on
# argv and never echoed.
PG_ENTRIES=()
PG_BYTES=()
PG_FAILED=()
PG_MODE="pg_dump"
PG_PGBACKREST_STOP=""
PG_PGBACKREST_STOP_UTC=""
PG_PGBACKREST_REASON=""

epoch_to_utc() { # $1 unix epoch
  jq -nr --argjson t "$1" '$t | strftime("%Y-%m-%dT%H:%M:%SZ")' 2>/dev/null || printf '%s' "$1"
}

check_pgbackrest_s3_fresh() { # sets PG_PGBACKREST_*; returns 0 iff pgBackRest S3 is active (status.code == 0) and fresh (< max age hours)
  PG_PGBACKREST_STOP=""
  PG_PGBACKREST_STOP_UTC=""
  PG_PGBACKREST_REASON=""
  case "$PGBACKREST_MAX_AGE_HOURS" in
    ""|*[!0-9]*) PG_PGBACKREST_REASON="invalid OFFHOST_PGBACKREST_MAX_AGE_HOURS '$PGBACKREST_MAX_AGE_HOURS'"; return 1 ;;
  esac
  command -v jq >/dev/null 2>&1 || { PG_PGBACKREST_REASON="jq not on PATH"; return 1; }

  local info_json="" rc=1 pgb_timeout="${OFFHOST_PGBACKREST_TIMEOUT:-30}"
  local pgb_lock_dir=""
  if [ -w "$STATE/run" ] || install -d -m 0700 "$STATE/run" 2>/dev/null; then
    pgb_lock_dir="$STATE/run/pgbackrest-lock"
  else
    pgb_lock_dir="${TMPDIR:-/tmp}/offhost-pgbackrest-lock.$$"
  fi
  install -d -m 0700 "$pgb_lock_dir" 2>/dev/null || true
  run_pgb_timeout() {
    if command -v timeout >/dev/null 2>&1; then
      timeout -k 5 "$pgb_timeout" "$@"
    else
      "$@"
    fi
  }
  if [ -n "${CHOIR_PGBACKREST_BIN:-}" ]; then
    [ -x "$CHOIR_PGBACKREST_BIN" ] || command -v "$CHOIR_PGBACKREST_BIN" >/dev/null 2>&1 || {
      PG_PGBACKREST_REASON="CHOIR_PGBACKREST_BIN not executable ($CHOIR_PGBACKREST_BIN)"
      return 1
    }
    info_json="$(run_pgb_timeout "$CHOIR_PGBACKREST_BIN" info --output=json 2>/dev/null)"; rc=$?
  elif [ ! -r "$PGBACKREST_CONF" ]; then
    PG_PGBACKREST_REASON="pgBackRest config not readable ($PGBACKREST_CONF)"
    return 1
  elif command -v pgbackrest >/dev/null 2>&1; then
    # Use a private lock-path under StateDirectory (or PrivateTmp) so running
    # under ProtectSystem=strict as root never hits EROFS on /run/choir-pgbackrest-lock
    # and never writes root-owned lock files into postgres's lock directory.
    info_json="$(run_pgb_timeout pgbackrest --config="$PGBACKREST_CONF" --stanza="$PGBACKREST_STANZA" --lock-path="$pgb_lock_dir" info --output=json 2>/dev/null)"; rc=$?
  elif command -v choir-pgbackrest >/dev/null 2>&1; then
    info_json="$(run_pgb_timeout choir-pgbackrest --lock-path="$pgb_lock_dir" info --output=json 2>/dev/null)"; rc=$?
  elif [ -x /run/current-system/sw/bin/choir-pgbackrest ]; then
    info_json="$(run_pgb_timeout /run/current-system/sw/bin/choir-pgbackrest --lock-path="$pgb_lock_dir" info --output=json 2>/dev/null)"; rc=$?
  else
    PG_PGBACKREST_REASON="pgbackrest binary not found"
    return 1
  fi
  [ "${pgb_lock_dir#"$STATE/run/"}" != "$pgb_lock_dir" ] || rm -rf "$pgb_lock_dir" 2>/dev/null || true

  if [ "$rc" -ne 0 ] || [ -z "$info_json" ]; then
    PG_PGBACKREST_REASON="pgbackrest info failed (exit $rc)"
    return 1
  fi

  local parsed
  if ! parsed="$(printf '%s' "$info_json" | jq -r --arg stanza "$PGBACKREST_STANZA" '
    if type != "array" then error("not array") else . end
    | ([.[] | select(.name == $stanza)] | first) as $s
    | if $s == null then "missing_stanza\t"
      elif ($s.status | type) != "object" or ($s.status.code | type) != "number" then "bad_status\t"
      elif $s.status.code != 0 then ("status_" + ($s.status.code | tostring) + "\t")
      else ([$s.backup[]? | select((.error // false) | not) | .timestamp.stop | select(type == "number" and . == floor)] | max // null) as $stop
        | if $stop == null then "no_backup\t"
          else "ok\t" + ($stop | tostring)
          end
      end
  ' 2>/dev/null)"; then
    PG_PGBACKREST_REASON="pgbackrest info output is not valid JSON"
    return 1
  fi

  local state="${parsed%%$'\t'*}"
  local stop_epoch="${parsed#*$'\t'}"
  case "$state" in
    ok) ;;
    missing_stanza) PG_PGBACKREST_REASON="stanza '$PGBACKREST_STANZA' not found"; return 1 ;;
    bad_status)     PG_PGBACKREST_REASON="stanza '$PGBACKREST_STANZA' status code missing"; return 1 ;;
    status_*)       PG_PGBACKREST_REASON="stanza '$PGBACKREST_STANZA' unhealthy (status code ${state#status_})"; return 1 ;;
    no_backup)      PG_PGBACKREST_REASON="stanza '$PGBACKREST_STANZA' has no completed backup"; return 1 ;;
    *)              PG_PGBACKREST_REASON="unexpected pgbackrest state '$state'"; return 1 ;;
  esac

  case "$stop_epoch" in
    ""|*[!0-9]*) PG_PGBACKREST_REASON="invalid backup stop timestamp '$stop_epoch'"; return 1 ;;
  esac
  [ "$stop_epoch" -gt 0 ] || { PG_PGBACKREST_REASON="non-positive backup stop timestamp '$stop_epoch'"; return 1; }

  local cur max_age_secs age
  cur="$(now)"
  max_age_secs=$(( PGBACKREST_MAX_AGE_HOURS * 3600 ))
  if [ "$stop_epoch" -gt $(( cur + 300 )) ]; then
    PG_PGBACKREST_REASON="backup stop timestamp $stop_epoch is in the future (now $cur)"
    return 1
  fi
  age=$(( cur - stop_epoch ))
  PG_PGBACKREST_STOP="$stop_epoch"
  PG_PGBACKREST_STOP_UTC="$(epoch_to_utc "$stop_epoch")"
  if [ "$age" -ge "$max_age_secs" ]; then
    PG_PGBACKREST_REASON="latest backup $PG_PGBACKREST_STOP_UTC is $(( age / 3600 ))h old (max ${PGBACKREST_MAX_AGE_HOURS}h)"
    return 1
  fi
  return 0
}

pg_stage() {
  local pwfile pgpass pw db f n rc ok=0
  PG_ENTRIES=(); PG_BYTES=(); PG_FAILED=(); PG_MODE="pg_dump"
  rm -rf "$PG_DIR"
  if check_pgbackrest_s3_fresh; then
    PG_MODE="pgbackrest-s3"
    local age_h=$(( ($(now) - PG_PGBACKREST_STOP) / 3600 ))
    log "pgbackrest S3 continuous backup active and fresh (stanza $PGBACKREST_STANZA status=0, latest stop $PG_PGBACKREST_STOP_UTC, age ${age_h}h < ${PGBACKREST_MAX_AGE_HOURS}h); skipping pg_dump"
    return 0
  fi
  log "pgbackrest S3 check did not qualify ($PG_PGBACKREST_REASON); running pg_dump"
  install -d -m 0700 "$PG_DIR" "$STATE/run"
  pwfile="$(cred pg-app-password)"
  if [ ! -r "$pwfile" ]; then
    err "pg-app-password is not readable ($(basename "$pwfile")); no PostgreSQL dump was made"
    for db in $PG_DATABASES; do PG_FAILED+=("$db"); done
    return 1
  fi
  pgpass="$(mktemp "$STATE/run/pgpass.XXXXXX")" || { err "could not create a pgpass file"; return 1; }
  chmod 0600 "$pgpass"
  pw="$(cat "$pwfile")"
  pw="${pw//\\/\\\\}"; pw="${pw//:/\\:}" # PGPASSFILE escapes backslash and colon
  printf '%s:%s:*:%s:%s\n' "$PG_HOST" "$PG_PORT" "$PG_USER" "$pw" > "$pgpass"
  pw=""
  for db in $PG_DATABASES; do
    case "$db" in ""|*[!A-Za-z0-9_]*) err "refusing database name '$db'"; PG_FAILED+=("$db"); ok=1; continue ;; esac
    f="$PG_DIR/$db.dump"
    PGPASSFILE="$pgpass" PGCONNECT_TIMEOUT=30 pg_dump -w -h "$PG_HOST" -p "$PG_PORT" -U "$PG_USER" -d "$db" \
      -Fc -Z "$PG_COMPRESS" -f "$f" >/dev/null 2>"$STATE/run/pg-$db.err"
    rc=$?
    if [ "$rc" -ne 0 ]; then
      err "pg_dump of $db failed ($(exit_cause "$rc" pg_dump)): $(head -c 200 "$STATE/run/pg-$db.err" | tr -d '\n')"
      rm -f "$f"; PG_FAILED+=("$db"); ok=1; continue
    fi
    if ! pg_restore --list "$f" > "$STATE/run/pg-$db.list" 2>"$STATE/run/pg-$db.err"; then
      err "pg_restore --list of the $db dump failed: $(head -c 200 "$STATE/run/pg-$db.err" | tr -d '\n')"
      rm -f "$f"; PG_FAILED+=("$db"); ok=1; continue
    fi
    n="$(grep -vc '^;' "$STATE/run/pg-$db.list" 2>/dev/null)"; n="${n:-0}"
    if ! [ "$n" -gt 0 ] 2>/dev/null; then
      err "the $db dump lists no entries; not trusted"
      rm -f "$f"; PG_FAILED+=("$db"); ok=1; continue
    fi
    PG_ENTRIES+=("$db=$n")
    PG_BYTES+=("$db=$(wc -c < "$f" | tr -d ' ')")
    log "pg_dump $db ok ($n entries, $(wc -c < "$f" | tr -d ' ') bytes)"
  done
  rm -f "$pgpass"
  return "$ok"
}
stage() {
  local ok=0 src
  install -d -m 0700 "$STAGING/sqlite" "$STAGING/vm-images" "$STATE/run"
  pg_stage || ok=1
  local auth_staged=0   # set only when THIS run copied auth.db: staging is not emptied, and an older copy must not answer for today
  for src in "$AUTH_DIR/auth.db" "$MAIL_DIR/mail.db"; do
    [ -f "$src" ] || continue
    if sqlite3 "$src" ".backup '$STAGING/sqlite/$(basename "$src")'"; then
      log "sqlite backup $(basename "$src") ok"
      [ "$(basename "$src")" = auth.db ] && auth_staged=1
    else
      err "sqlite backup of $(basename "$src") failed"; ok=1
    fi
  done
  # The account-deletion ledger (internal/accountpurge, beside auth.db): the
  # hash of every account whose purge began or finished, no user id and no
  # address. It is copied AFTER auth.db's snapshot, so it holds at least every
  # deletion the snapshot's auth.db knows of, and it travels off-host because a
  # restore after a total loss of this host has only what the repository holds:
  # a ledger that stayed here would be lost with the host, and every account
  # purged since the restored snapshot would come back unnoticed (privacy
  # policy, "backups"; scripts/off-host-restore-drill.sh piece "deletions").
  # "No ledger" travels too, as a marker file, and only when this run's copy of
  # auth.db counts no deletion: a restore drill must tell "no deletion has ever
  # begun" from "the ledger was lost" (2026-11-28: it could not, and failed on a
  # host that had never deleted an account). A ledger that is gone while auth.db
  # counts deletions, or while an earlier run's copy is still in staging, is a
  # lost ledger: no marker, and the run is partial. When auth.db cannot be asked
  # there is no marker either, and the drill fails as it did before.
  # The copy is opened immutable: a plain or read-only open of a WAL database
  # writes -shm and -wal files beside it, and those would travel in the snapshot
  # (seen on Node B, 2026-11-28).
  local ledger="$AUTH_DIR/account-deletion-ledger.jsonl" none="$STAGING/sqlite/account-deletion-ledger.none" n
  rm -f "$none"
  if [ -e "$ledger" ]; then
    if cp "$ledger" "$STAGING/sqlite/account-deletion-ledger.jsonl" 2>/dev/null; then
      log "deletion ledger copied: $(grep -c '' "$STAGING/sqlite/account-deletion-ledger.jsonl") lines"
    else
      err "the deletion ledger could not be copied; a restore could bring deleted accounts back unnoticed"; ok=1
    fi
  elif [ -e "$STAGING/sqlite/account-deletion-ledger.jsonl" ]; then
    err "the deletion ledger is gone from the host, and an earlier run copied one; that copy still travels, and a restore could bring back accounts deleted since it"; ok=1
  elif [ "$auth_staged" = 1 ] && n="$(sqlite3 "file:$STAGING/sqlite/auth.db?immutable=1" "select count(*) from account_deletions" 2>/dev/null)" && [ "$n" = 0 ]; then
    printf 'no account deletion had begun at %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" > "$none"
    log "no deletion ledger yet (no account deletion has begun); recorded for the restore drill"
  elif [ -n "${n:-}" ] && [ "$n" -gt 0 ] 2>/dev/null; then
    err "there is no deletion ledger, and auth.db records $n account deletion(s); a restore could bring deleted accounts back unnoticed"; ok=1
  else
    log "no deletion ledger yet, and auth.db could not be asked whether a deletion has begun; nothing recorded"
  fi
  # Reflink clones are atomic per file: a crash-consistent image. They pin
  # copy-on-write extents while they exist; the EXIT trap removes them.
  rm -rf "$STAGING/vm-images"; install -d -m 0700 "$STAGING/vm-images"
  if ! select_images; then
    [ -n "$IMAGE_ERR" ] && err "$IMAGE_ERR"
    err "guest images not selected${IMAGE_MISSING[*]:+; missing for: ${IMAGE_MISSING[*]}}"; ok=1
  fi
  for src in "${IMAGES[@]}"; do
    local id; id="$(basename "$(dirname "$src")")"
    install -d -m 0700 "$STAGING/vm-images/$id"
    if ! cp --reflink=always "$src" "$STAGING/vm-images/$id/data.img" 2>/dev/null; then
      err "reflink clone of a guest data image failed; it is not in this run"
      rm -rf "$STAGING/vm-images/$id"; ok=1
    fi
  done
  {
    jq -nc --arg run "$RUN_ID" --arg pg_mode "$PG_MODE" \
      --argjson pgbackrest_latest_stop "${PG_PGBACKREST_STOP:-null}" \
      --arg pgbackrest_latest_stop_utc "${PG_PGBACKREST_STOP_UTC:-}" \
      --arg ent "${PG_ENTRIES[*]:-}" --arg bytes "${PG_BYTES[*]:-}" \
      --arg failed "${PG_FAILED[*]:-}" --arg restic "$(restic version 2>/dev/null | head -1)" \
      --arg pg "$(pg_dump --version 2>/dev/null | head -1)" \
      '{run_id:$run, pg_mode:$pg_mode, pgbackrest_latest_stop:$pgbackrest_latest_stop, pgbackrest_latest_stop_utc:$pgbackrest_latest_stop_utc, pg_entries:$ent, pg_bytes:$bytes, pg_failed:$failed, restic:$restic, pg_dump:$pg}'
  } > "$STAGING/manifest.json"
  return "$ok"
}
# The dumps are the largest thing staged and are in the snapshot once restic
# has run; they are removed at the end of every run, with the image clones.
cleanup_clones() { rm -rf "$STAGING/vm-images" "$PG_DIR" 2>/dev/null || true; rm -f "$STATE"/run/pgpass.* 2>/dev/null || true; }

disk_guard() {
  local free_kib
  free_kib="$(df -Pk "$ROOT" | awk 'NR==2{print $4}')"
  if [ "$((free_kib / 1048576))" -lt "$MIN_FREE_GIB" ]; then
    err "disk guard: $((free_kib / 1048576)) GiB free on $ROOT, need $MIN_FREE_GIB; the PostgreSQL dumps and image clones need room"
    return 1
  fi
}

# ---- subcommands -------------------------------------------------------
cmd_plan() {
  [ "$IMAGE_MODE" = all-local ] || need jq || return
  local rc=0 db
  resolve_paths
  echo "would back up:"; printf '  %s\n' "${PATHS[@]}"
  select_images || rc=3
  echo "excluded:";      printf '  %s\n' "${EXCLUDES[@]}" "${IMAGED_EXCLUDES[@]:-}"; big_dir_excludes | sed 's/^/  /'
  echo "absent:";        printf '  %s\n' "${SKIPPED[@]:-}"
  echo "shards (own restic runs and snapshots; the main run excludes these directories):"
  local b d n i
  for b in $BIG_DIRS; do
    d="${b%%:*}"; n="${b##*:}"
    for (( i = 0; i < n; i++ )); do
      echo "  shard-$d-$i: $ART/sha256/$d"; shard_excludes "$ART/sha256/$d" "$n" "$i" | sed 's/^/    exclude /'
    done
  done
  if check_pgbackrest_s3_fresh; then
    echo "postgresql (pgbackrest-s3): active and fresh (stanza $PGBACKREST_STANZA status=0, latest stop $PG_PGBACKREST_STOP_UTC); skipping pg_dump"
  else
    echo "postgresql dumps (pg_dump fallback: $PG_PGBACKREST_REASON; made before restic, removed after; ${PG_USER}@${PG_HOST}:${PG_PORT}):"
    for db in $PG_DATABASES; do printf '  %s -> %s/%s.dump\n' "$db" "$PG_DIR" "$db"; done
  fi
  local img_label="${IMAGE_COMPUTERS:-every computer}"
  [ "$IMAGE_MODE" = auto ] && img_label="auto (site $EFFECTIVE_SITE_ID)"
  echo "guest images: $img_label"; printf '  %s\n' "${IMAGES[@]:-}"
  echo "missing images:"; printf '  %s\n' "${IMAGE_MISSING[@]:-}"
  [ -z "$IMAGE_ERR" ] || echo "$IMAGE_ERR"
  [ "$REQUIRED_MISSING" = 0 ] || { echo "a required path is absent"; return 3; }
  return "$rc"
}

cmd_backup() {
  local result=ok rc ex sid started added
  need ssh restic jq sqlite3 systemctl pg_dump pg_restore || return
  started="$(now)"
  trap 'cleanup_clones; tunnel_down; attempt_interrupted' EXIT
  attempt_start attempt "\"last_attempt_epoch\":$started"
  if ! disk_guard; then
    attempt_end disk-guard ""
    return 4
  fi
  tunnel_up || { attempt_end no-tunnel ""; return 1; }
  restic_env daily
  # A run killed mid-command loses its tunnel in the same instant, so restic
  # cannot delete its lock and the next run is refused (item 18, run 5).
  # unlock removes only locks whose process is gone.
  R unlock >/dev/null 2>&1 || true
  R cat config >/dev/null 2>&1 || { err "repository is not initialised or unreachable (run: off-host-backup.sh init)"; attempt_end no-repo ""; return 1; }
  stage || result=partial
  local cause=""
  [ "${#PG_FAILED[@]}" = 0 ] || cause="PostgreSQL dump failed or unusable: ${PG_FAILED[*]}"
  if [ -n "$IMAGE_ERR" ]; then
    cause="${cause:+$cause; }$IMAGE_ERR"
  elif [ "${#IMAGE_MISSING[@]}" -gt 0 ]; then
    cause="${cause:+$cause; }guest image missing for: ${IMAGE_MISSING[*]}"
  fi
  resolve_paths
  [ "$REQUIRED_MISSING" = 0 ] || { err "a required path is absent: ${SKIPPED[*]}"; result=partial; }
  local args=()
  for ex in "${EXCLUDES[@]}" "${IMAGED_EXCLUDES[@]:-}"; do [ -n "$ex" ] && args+=(--exclude "$ex"); done
  while read -r ex; do [ -n "$ex" ] && args+=(--exclude "$ex"); done < <(big_dir_excludes)
  local full_parent; full_parent="$(jq -r '.last_snapshot_id // empty' "$STATUS" 2>/dev/null)"
  # One restic process per group, so its tree memory is freed between them.
  # Main first: it carries the PostgreSQL dumps and the sqlite copies.
  local sum_added=0 shards_json='{}' b d n i parent part_args=() sid_i added_i
  # --no-scan: the scanner only feeds progress totals, and walks and
  # lstats all 11M files a second time beside the backup's own walk.
  R backup --host "$RESTIC_HOST_TAG" --tag daily --tag "run-$RUN_ID" --json --no-scan "${args[@]}" "${PATHS[@]}" \
    > "$STATE/run/backup.json" 2> "$STATE/run/backup.err"
  rc=$?
  if [ "$rc" -eq 3 ]; then result=partial; err "restic: some files were unreadable"
  elif [ "$rc" -ne 0 ]; then
    err "restic backup failed ($(exit_cause "$rc" restic)): $(tail -c 300 "$STATE/run/backup.err" | tr -d '\n')"
    attempt_end failed "$(exit_cause "$rc" restic)"
    return 1
  fi
  sid="$(jq -r 'select(.message_type=="summary") | .snapshot_id' "$STATE/run/backup.json" | tail -1)"
  added="$(jq -r 'select(.message_type=="summary") | .data_added' "$STATE/run/backup.json" | tail -1)"
  log "snapshot ${sid:-unknown} added ${added:-?} bytes"
  sum_added="${added:-0}"
  for b in $BIG_DIRS; do
    d="${b%%:*}"; n="${b##*:}"
    [ -d "$ART/sha256/$d" ] || continue
    for (( i = 0; i < n; i++ )); do
      parent="$(R snapshots --host "$RESTIC_HOST_TAG" --tag "shard-$d-$i" --json 2>/dev/null \
        | jq -r '[.[].snapshots[]?] | sort_by(.time) | last | .id // empty' 2>/dev/null)"
      [ -n "$parent" ] || parent="$full_parent"
      part_args=()
      while read -r ex; do part_args+=(--exclude "$ex"); done < <(shard_excludes "$ART/sha256/$d" "$n" "$i")
      [ -z "$parent" ] || part_args+=(--parent "$parent")
      R backup --host "$RESTIC_HOST_TAG" --tag daily --tag "run-$RUN_ID" --tag "shard-$d-$i" --json --no-scan \
        "${part_args[@]}" "$ART/sha256/$d" > "$STATE/run/backup-$d-$i.json" 2> "$STATE/run/backup-$d-$i.err"
      rc=$?
      if [ "$rc" -eq 3 ]; then result=partial; err "restic shard $d-$i: some files were unreadable"
      elif [ "$rc" -ne 0 ]; then
        err "restic backup of shard $d-$i failed ($(exit_cause "$rc" restic)): $(tail -c 300 "$STATE/run/backup-$d-$i.err" | tr -d '\n')"
        attempt_end failed "shard $d-$i: $(exit_cause "$rc" restic)"
        return 1
      fi
      sid_i="$(jq -r 'select(.message_type=="summary") | .snapshot_id' "$STATE/run/backup-$d-$i.json" | tail -1)"
      added_i="$(jq -r 'select(.message_type=="summary") | .data_added' "$STATE/run/backup-$d-$i.json" | tail -1)"
      log "shard $d-$i snapshot ${sid_i:-unknown} added ${added_i:-?} bytes"
      sum_added=$(( sum_added + ${added_i:-0} ))
      shards_json="$(jq -c --arg k "$d-$i" --arg v "${sid_i:-}" '. + {($k): $v}' <<<"$shards_json")"
    done
  done
  added="$sum_added"
  # No `restic check` here: walking every tree of a 9.7 million file
  # source runs past the unit's memory line for hours (problem doc section
  # 13 item 18). The weekly verify carries the structural check.
  local raw; raw="$(repo_pack_bytes daily)"
  local skipped_json; skipped_json="$(printf '%s\n' "${SKIPPED[@]:-}" | jq -R . | jq -sc 'map(select(length>0))')"
  status_merge <<EOF
{"last_attempt_result":"$result","last_attempt_cause":$(jq -nc --arg v "$cause" '$v'),"last_pg_mode":$(jq -nc --arg v "$PG_MODE" '$v'),"last_pg_entries":$(jq -nc --arg v "${PG_ENTRIES[*]:-}" '$v'),"last_snapshot_id":"${sid:-}","last_shard_snapshots":$shards_json,"last_bytes_added":${added:-0},"repo_raw_bytes":${raw:-0},"skipped":$skipped_json,"duration_seconds":$(( $(now) - started ))}
EOF
  if [ "$result" = ok ]; then
    local first; first="$(jq -r '.first_success_epoch // empty' "$STATUS" 2>/dev/null)"
    [ -n "$first" ] || first="$(now)"
    status_merge <<EOF
{"last_success_epoch":$(now),"first_success_epoch":$first}
EOF
    return 0
  fi
  return 3
}

cmd_verify() {
  local week n rc
  need ssh restic jq || return
  trap 'tunnel_down; attempt_interrupted' EXIT
  install -d -m 0700 "$STATE/run"
  attempt_start verify
  tunnel_up || { attempt_end failed "no tunnel"; return 1; }
  restic_env daily
  week="$(date -u +%V)"; n=$(( (10#$week % 10) + 1 ))
  # Two connections: restic's tree loaders are connections + GOMAXPROCS
  # + 1 (the unit sets GOMAXPROCS=2), each holding a decoded tree; trees
  # over 50 MiB go to one loader of their own (restic 0.19.1
  # internal/data/tree_stream.go, StreamTrees).
  R -o rest.connections=2 check --with-cache --read-data-subset="$n/10" >/dev/null 2>"$STATE/run/verify.err"; rc=$?
  if [ "$rc" -ne 0 ]; then
    err "verify $n/10 failed ($(exit_cause "$rc" restic)): $(tail -c 300 "$STATE/run/verify.err" | tr -d '\n')"
    attempt_end failed "$(exit_cause "$rc" restic)"
    return 1
  fi
  log "verify $n/10 ok"
  status_merge <<EOF
{"last_verify_result":"ok","last_verify_cause":"","last_verify_epoch":$(now),"last_verify_subset":"$n/10"}
EOF
}

result_fresh() { # $1 attempt|verify, $2 label: 1 when the last result is not good
  local r cause pid
  r="$(jq -r --arg k "last_${1}_result" '.[$k] // "none"' "$STATUS")"
  cause="$(jq -r --arg k "last_${1}_cause" '.[$k] // ""' "$STATUS")"
  case "$r" in
    ok|none) return 0 ;;
    running)
      pid="$(jq -r --arg k "last_${1}_pid" '.[$k] // 0' "$STATUS")"
      if [ "$pid" -gt 0 ] 2>/dev/null && { tr '\0' ' ' < "/proc/$pid/cmdline" 2>/dev/null || ps -p "$pid" -o args= 2>/dev/null; } | grep -q 'off-\?host-backup'; then
        log "a $2 run is in progress (pid $pid)"; return 0
      fi
      err "last $2 was interrupted: marked running, and its process ($pid) is gone"; return 1 ;;
    *) err "last $2 was '$r'${cause:+ ($cause)}"; return 1 ;;
  esac
}

cmd_freshness() {
  local bad=0 t last first v raw
  need jq || return
  [ -s "$STATUS" ] || { err "no status.json: the backup has never run"; return 1; }
  t="$(now)"
  last="$(jq -r '.last_success_epoch // 0' "$STATUS")"
  first="$(jq -r '.first_success_epoch // 0' "$STATUS")"
  v="$(jq -r '.last_verify_epoch // 0' "$STATUS")"
  raw="$(jq -r '.repo_raw_bytes // 0' "$STATUS")"
  if [ "$last" -eq 0 ] || [ $(( (t - last) / 3600 )) -gt "$MAX_AGE_HOURS" ]; then
    err "STALE: last successful backup $(( (t - last) / 3600 )) h ago (max $MAX_AGE_HOURS); last attempt: $(jq -r '.last_attempt_result // "none"' "$STATUS")"; bad=1
  fi
  result_fresh attempt backup || bad=1
  result_fresh verify verify || bad=1
  result_fresh prune prune || bad=1
  # The prune clock starts when this check first sees status.json without
  # one (the weekly prune was added after the backup's first success), so
  # deploying the unit does not fail the check at once.
  local pr since; pr="$(jq -r '.last_prune_epoch // 0' "$STATUS")"
  since="$(jq -r '.prune_since_epoch // 0' "$STATUS")"
  if [ "$since" -eq 0 ]; then
    since="$t"; echo "{\"prune_since_epoch\":$t}" | status_merge
  fi
  [ "$pr" -gt "$since" ] && since="$pr"
  if [ $(( (t - since) / 3600 )) -gt "$MAX_PRUNE_AGE_HOURS" ]; then
    err "no successful prune in $MAX_PRUNE_AGE_HOURS h (last: $([ "$pr" -eq 0 ] && echo never || echo "$(( (t - pr) / 3600 )) h ago"))"; bad=1
  fi
  if [ "$first" -gt 0 ] && [ $(( (t - first) / 3600 )) -gt "$MAX_VERIFY_AGE_HOURS" ] && { [ "$v" -eq 0 ] || [ $(( (t - v) / 3600 )) -gt "$MAX_VERIFY_AGE_HOURS" ]; }; then
    err "no passing verify in $MAX_VERIFY_AGE_HOURS h"; bad=1
  fi
  if [ "$raw" -gt $(( QUOTA_GIB * 1073741824 / 100 * 80 )) ]; then
    err "QUOTA: repository is $(( raw / 1073741824 )) GiB, over 80% of the $QUOTA_GIB GiB quota on node-a"; bad=1
  fi
  [ "$bad" = 0 ] && log "fresh: last success $(( (t - last) / 60 )) min ago, repo $(( raw / 1073741824 )) GiB of $QUOTA_GIB"
  return "$bad"
}

cmd_init() {
  need ssh restic || return
  trap 'tunnel_down' EXIT
  tunnel_up || return 1
  local repo
  for repo in daily archive; do
    restic_env "$repo"
    if R cat config >/dev/null 2>&1; then log "$repo repository already initialised"
    else R init --repository-version 2 && log "$repo repository initialised"; fi
  done
}

cmd_archive() { # TAG PATH...: tape-cleanup archive; verifies by re-reading everything
  local tag="${1:-}"; shift || true
  [ -n "$tag" ] && [ "$#" -gt 0 ] || { echo "usage: archive TAG PATH..." >&2; return 2; }
  need ssh restic || return
  trap 'tunnel_down' EXIT
  tunnel_up || return 1
  restic_env archive
  R backup --host "$RESTIC_HOST_TAG" --tag archive --tag "$tag" "$@" || return 1
  R check --read-data || { err "archive verification failed; do NOT delete the local files"; return 1; }
  log "archive $tag stored and fully re-read; local deletion may proceed under the cleanup mission's own rules"
}

cmd_keygen() { # owner, interactive, once. Prints the restic password to the terminal only.
  # htpasswd is not installed on Node B; nix-shell supplies it. Checked
  # before any key is written: a key without its htpasswd line makes a
  # rerun refuse (the keys exist) while node-a still cannot authenticate.
  need ssh-keygen base64 || return
  command -v htpasswd >/dev/null 2>&1 || command -v nix-shell >/dev/null 2>&1 || need htpasswd || return
  [ -t 1 ] && [ -e /dev/tty ] || { err "keygen prints the password once and needs a terminal"; return 2; }
  install -d -m 0700 "$SECRETS_DIR"
  umask 077
  local f
  for f in restic-password rest-password ssh-key; do
    [ -e "$SECRETS_DIR/$f" ] && { err "$SECRETS_DIR/$f exists; refusing to overwrite a key"; return 2; }
  done
  head -c 32 /dev/urandom | base64 | tr -d '\n' > "$SECRETS_DIR/restic-password"
  head -c 32 /dev/urandom | base64 | tr -d '\n=/+' > "$SECRETS_DIR/rest-password"
  ssh-keygen -q -t ed25519 -N "" -C "node-b-offhost-backup" -f "$SECRETS_DIR/ssh-key"
  {
    echo "== COPY THIS TO THE OWNER'S OFFLINE MEDIUM NOW. It is shown once. =="
    echo "restic repository password:"
    cat "$SECRETS_DIR/restic-password"; echo
    echo
    echo "== Give node-a's agent these two lines (neither is secret) =="
    echo "ssh public key:"; cat "$SECRETS_DIR/ssh-key.pub"
    echo "htpasswd line:"
    # bcrypt (apache htpasswd -B): rest-server did not accept apr1/md5 hashes
    # when tested; bcrypt and {SHA} entries authenticate. -i reads stdin.
    if command -v htpasswd >/dev/null 2>&1; then
      htpasswd -niB "$REST_USER" < "$SECRETS_DIR/rest-password"
    else
      REST_USER="$REST_USER" nix-shell -p apacheHttpd --run 'htpasswd -niB "$REST_USER"' < "$SECRETS_DIR/rest-password"
    fi
    echo
    echo "Still to place by hand: $SECRETS_DIR/known-hosts (node-a's host key, verified out of band)."
  } > /dev/tty
}

# Which snapshots the prune forgets. Input: `restic snapshots --json` on
# stdin. A snapshot set is the main snapshot plus one snapshot per shard,
# all tagged run-<id> (the id sorts by time). Sets are kept or forgotten
# whole, so a shard never outlives or loses its main snapshot. Complete:
# main + every shard ($1 shards in all), or a set from before the split
# (no shard tags, older than the first shard-bearing set). The newest $2
# complete sets stay, and every set at least as new as the oldest of them
# (a run in flight or a failed run among them); with no complete set,
# nothing is forgotten. Snapshots without a run tag are never touched.
# Output: {"keep":[run ids],"forget":[snapshot ids]}.
prune_select() { # $1 shards in a complete set, $2 sets to keep
  jq -c --argjson total "$1" --argjson keep "$2" '
    [ .[] | if (type == "object" and has("snapshots")) then .snapshots[] else . end ]
    | map(select((.tags // []) | index("daily")))
    | map(. + {run: ((.tags | map(select(startswith("run-"))) | first) // null),
               shard: (((.tags | map(select(startswith("shard-"))) | first) // null) != null)})
    | map(select(.run != null)) as $r
    | ($r | map(select(.shard) | .run) | min) as $firstshard
    | ($r | group_by(.run) | map({run: .[0].run, main: (map(select(.shard | not)) | length), shards: (map(select(.shard)) | length)})) as $sets
    | ($sets | map(select(.main >= 1 and (.shards == $total or (.shards == 0 and ($firstshard == null or .run < $firstshard)))) | .run) | sort | reverse) as $complete
    | if ($complete | length) == 0 then {keep: ($sets | map(.run)), forget: []}
      else ($complete[:$keep] | last) as $cutoff
        | {keep: ($sets | map(select(.run >= $cutoff) | .run) | sort),
           forget: ($r | map(select(.run < $cutoff) | .id))}
      end'
}

cmd_prune() {
  local started rc plan shards_total b ids=() before after n_forget keep_json
  need ssh restic jq || return
  started="$(now)"
  trap 'tunnel_down; attempt_interrupted' EXIT
  install -d -m 0700 "$STATE/run"
  attempt_start prune
  # The prune credentials and port for the shared tunnel and restic helpers.
  NODE_A_SSH_USER="$PRUNE_SSH_USER"; REMOTE_REST_PORT="$PRUNE_REMOTE_PORT"; LOCAL_PORT="$PRUNE_LOCAL_PORT"
  SSH_KEY_CRED=prune-ssh-key; REST_PW_CRED=prune-rest-password
  tunnel_up || { attempt_end failed "no tunnel"; return 1; }
  restic_env daily
  # node-a's timer starts the prune server shortly before this unit; the
  # forward is up before the server may be, so wait for the repository.
  local waited=0
  until R cat config >/dev/null 2>&1; do
    if [ "$waited" -ge "$PRUNE_WAIT_SECONDS" ]; then
      err "prune server on node-a does not answer (is its window open? credentials placed?)"
      attempt_end failed "prune server unreachable"; return 1
    fi
    sleep 10; waited=$(( waited + 10 ))
  done
  R unlock >/dev/null 2>&1 || true # removes only locks whose process is gone
  shards_total=0
  for b in $BIG_DIRS; do shards_total=$(( shards_total + ${b##*:} )); done
  R snapshots --json > "$STATE/run/prune-snapshots.json" 2> "$STATE/run/prune.err" \
    || { err "restic snapshots failed: $(tail -c 300 "$STATE/run/prune.err" | tr -d '\n')"; attempt_end failed "snapshots listing failed"; return 1; }
  plan="$(prune_select "$shards_total" "$PRUNE_KEEP" < "$STATE/run/prune-snapshots.json")" \
    || { err "could not read the snapshot list"; attempt_end failed "snapshot list unreadable"; return 1; }
  while read -r b; do [ -n "$b" ] && ids+=("$b"); done < <(jq -r '.forget[]' <<<"$plan")
  keep_json="$(jq -c '.keep' <<<"$plan")"
  n_forget="${#ids[@]}"
  before="$(repo_pack_bytes daily)"
  log "prune: keeping sets $keep_json; forgetting $n_forget snapshots"
  if [ "$n_forget" -gt 0 ]; then
    R forget "${ids[@]}" > "$STATE/run/prune-forget.out" 2> "$STATE/run/prune.err"; rc=$?
    if [ "$rc" -ne 0 ]; then
      err "restic forget failed ($(exit_cause "$rc" restic)): $(tail -c 300 "$STATE/run/prune.err" | tr -d '\n')"
      attempt_end failed "forget: $(exit_cause "$rc" restic)"; return 1
    fi
  fi
  R prune --max-unused 5% > "$STATE/run/prune.out" 2> "$STATE/run/prune.err"; rc=$?
  if [ "$rc" -ne 0 ]; then
    err "restic prune failed ($(exit_cause "$rc" restic)): $(tail -c 300 "$STATE/run/prune.err" | tr -d '\n')"
    attempt_end failed "prune: $(exit_cause "$rc" restic)"; return 1
  fi
  after="$(repo_pack_bytes daily)"
  log "prune ok: repository ${before:-?} -> ${after:-?} bytes"
  status_merge <<EOF
{"last_prune_result":"ok","last_prune_cause":"","last_prune_epoch":$(now),"last_prune_forgotten":$n_forget,"last_prune_kept_runs":$keep_json,"last_prune_bytes_before":${before:-0},"last_prune_bytes_after":${after:-0},"last_prune_duration_seconds":$(( $(now) - started )),"repo_raw_bytes":${after:-0}}
EOF
}

cmd_prune_keygen() { # owner, once. Prints only public material (key, htpasswd line).
  need ssh-keygen base64 || return
  command -v htpasswd >/dev/null 2>&1 || command -v nix-shell >/dev/null 2>&1 || need htpasswd || return
  install -d -m 0700 "$SECRETS_DIR"
  umask 077
  local f
  for f in prune-ssh-key prune-rest-password; do
    [ -e "$SECRETS_DIR/$f" ] && { err "$SECRETS_DIR/$f exists; refusing to overwrite a key"; return 2; }
  done
  head -c 32 /dev/urandom | base64 | tr -d '\n=/+' > "$SECRETS_DIR/prune-rest-password"
  ssh-keygen -q -t ed25519 -N "" -C "node-b-offhost-prune" -f "$SECRETS_DIR/prune-ssh-key"
  echo "== Give node-a's owner these two lines (neither is secret) =="
  echo "prune ssh public key (services.choirBackupTarget.prune.keys):"; cat "$SECRETS_DIR/prune-ssh-key.pub"
  echo "htpasswd line (/var/lib/choir-backup/htpasswd-prune, root, 0600; the user is the repository user):"
  if command -v htpasswd >/dev/null 2>&1; then
    htpasswd -niB "$REST_USER" < "$SECRETS_DIR/prune-rest-password"
  else
    REST_USER="$REST_USER" nix-shell -p apacheHttpd --run 'htpasswd -niB "$REST_USER"' < "$SECRETS_DIR/prune-rest-password"
  fi
}

case "${1:-}" in
  keygen) shift; cmd_keygen "$@" ;;
  init) shift; cmd_init "$@" ;;
  plan) shift; cmd_plan "$@" ;;
  backup) shift; cmd_backup "$@" ;;
  verify) shift; cmd_verify "$@" ;;
  freshness) shift; cmd_freshness "$@" ;;
  archive) shift; cmd_archive "$@" ;;
  prune-keygen) shift; cmd_prune_keygen "$@" ;;
  prune) shift; cmd_prune "$@" ;;
  *) sed -n '2,28p' "$0" >&2; exit 2 ;;
esac
