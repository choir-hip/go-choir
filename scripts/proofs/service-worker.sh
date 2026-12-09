#!/usr/bin/env bash
# The deployed proof of the podcast worker in a service VM (station W4 of
# docs/design/service-vm-worker-slice-2026-12-07.md, section 13.5, steps 0 to 9).
# Run by the lead from the developer machine against staging, with ssh to Node A
# and to home only for what no route exposes. Modelled on
# scripts/proofs/service-vm.sh; bash 3.2 and jq are enough.
#
#   scripts/proofs/service-worker.sh --observe --out DIR
#   scripts/proofs/service-worker.sh --full --out DIR [--steps 0,1,2,3,4,5,9] [options]
#   scripts/proofs/service-worker.sh --selftest
#
# The service is service:podcast-worker (VM id service-podcast-worker, catalog
# name podcast-worker). Hosts are ssh aliases from the environment, never
# written here:
#   PROOF_NODE_A   the site that runs the worker (and the six computers)
#   PROOF_HOME     the home host (its vmctl supervises; its log, its database,
#                  the platform's corpusd, and today the host unit of the worker)
# Everything printed, and every line of the result file, is redacted: IPv4 and
# IPv6 addresses become <ip>, a run of 16 or more hex digits becomes <id:abcd>,
# and the two aliases become <node-a> and <home>. No key is ever read into
# output: the key file on Node A is looked at by owner, mode, size, change time
# and inode only; the old key file on this machine is given to curl on stdin.
#
# Steps (the design's 13.5). "does" is what this script performs; "checks" is
# what the lead did first and the script reads back:
#   0 checks  the key file on Node A (root, 0400, directory 0700, not empty);
#             Node B's host unit(s) stopped; the Mac worker stopped (an
#             attestation: --mac-worker-stopped, nothing observes it from here).
#             does: the six computers' boot epochs, the platform's list of
#             episodes that need a transcript (the chosen set), the refresh plan.
#   1 checks  the deploy: the declaration (catalog, ceiling, site) agrees, the
#             worker is healthy on the declared image, boot epoch 1, its launch
#             record and the ceiling name the secret. does: the reads.
#   2 does    the tap's rules in four tables equal the expected set
#             (PROOF_EXPECT_RULES); the guest's reach script asked what it can
#             reach: public 443 and 80, DNS, the platform's name yes; public 22,
#             every host service port, Node A's own public address, another
#             guest, a private address, IPv6 no.
#   3 does    waits (bounded) for an episode of step 0's list to have a
#             transcript on the platform; records the episode, the audio
#             seconds, the wall seconds and the VM process's peak memory.
#   4 does    restarts Node A's controller (the vmctl unit): same pid, same boot
#             epoch, same rules.
#   5 does    kills the worker's Firecracker once (the one process whose argv
#             names the service): the supervisor restarts it; the data disk is
#             the same file; the next episode completes.
#   6 checks  a deploy that changes Go outside the worker's listed directories:
#             the boot epoch and the image did not move.
#   7 checks  the lead removed the key file and stopped and started the service:
#             run once with the file absent (secret wait, not held, not running);
#             the lead puts the file back; run again (it started, epoch rose).
#   8 checks  the lead rotated the key, stopped and started, revoked the old
#             one. does: the key file changed, a transcript posts, the old key
#             (--old-key-file) is refused with a decoded 401 or 403.
#   9 does    the six computers' boot epochs equal step 0's.
# Mutating acts: step 4 (a systemctl restart of the vmctl unit) and step 5 (a
# SIGKILL of the worker's Firecracker pid, checked against its --id just before).
# The id is checked against service:podcast-worker before a command is built.
# Never: a computer is stopped or restarted, data is deleted, configuration is
# changed, a key is read or written. The default steps are 0,1,2,3,4,5,9;
# 6, 7 and 8 are run after the lead's act. Steps run in ascending order.
#
# Failure list (written before the code; each clause is a selftest case):
#   F1  an answer that is missing, unreadable or does not decode is a FAIL, never
#       "denied", "absent", "stopped" or "empty": record, host state, status, tap
#       rules (a table that did not answer), key file (an ssh error is not
#       "absent"), unit states, episode list, transcript, memory read, old-key code.
#   F2  reach: every named target must be answered; allowed ones must be true,
#       denied ones false; too few names, a missing answer or a wrong value fails.
#   F3  a mutating act is built only for service:podcast-worker.
#   F4  a computer's boot epoch or running release moving fails and stops.
#   F5  step 3 passes only for an episode that was pending at step 0 and now has a
#       transcript with segments; audio seconds, wall seconds and peak memory
#       are decoded numbers above zero.
#   F6  the key file: owner root, mode 0400, directory 0700, size above zero.
#   F7  Node B's host unit running (or unreadable) fails step 0.
#   F8  the rules differ from the expected set, or no expected set is named; a
#       controller restart that changes the pid or boot epoch fails.
#   F9  after the kill: boot epoch + 1, healthy, the data image the same file,
#       and a next episode transcribed; none of these inferred.
#   F10 the old key must answer 401 or 403; 000, 200 or 5xx is a FAIL.
#   F11 the secret-wait look: file absent, not running, no restart counted (epoch
#       unmoved), a SERVICE-SECRET-WAIT line, the service not held.
#   F12 the Mac worker attestation is required; nothing else stands for it.
#   F13 output holds no address, alias or long id.
#
# Options (or PROOF_* environment):
#   --out DIR            where result.jsonl and the baseline files go (required)
#   --steps LIST         for --full
#   --since TS           journal start for steps 5 to 8 (journalctl --since; name the zone)
#   --old-key-file PATH  step 8: a file on this machine holding the revoked key
#   --mac-worker-stopped step 0: the lead stopped the Mac worker
#   --first-deploy       step 1: also require BootEpoch 1 (the first start after the declaring deploy; PROOF_FIRST_DEPLOY=1).
#                        Without it step 1 takes any BootEpoch >= 1: a later run finds the worker past its first start
#   --expect-commit SHA  step 0: the deployed commit the public health header names
# Environment: PROOF_NODE_A PROOF_HOME CHOIR_HOST (the public site, step 8)
#   PROOF_STATE_DIR (default /var/lib/go-choir/vm-state)
#   PROOF_SECRETS_DIR (default /var/lib/go-choir/service-secrets)
#   PROOF_UNIT_VMCTL (default go-choir-vmctl; must contain "vmctl")
#   PROOF_NODEB_UNITS (default "go-choir-podcast-worker go-choir-podcast-decode")
#   PROOF_CORPUSD_URL (default http://127.0.0.1:8086, read on home with the host credential)
#   PROOF_EXPECT_COMPUTERS (default 6)  PROOF_SERVICE_TAP (default the derived tap)
#   PROOF_EXPECT_RULES  a file of the compiled rule set, lines "TABLE rule" with
#     TABLE one of v4filter v4nat v6filter v6nat (required for step 2)
#   PROOF_REACH_ALLOW_TCP  host:port,host:port,...  (at least 3: public 443, public 80, the platform's name on 443)
#   PROOF_REACH_DENY_TCP   host:port,...  (at least 4: public 22, Node A's public address, another guest, a private
#     address, public IPv6)
#   PROOF_REACH_HOST_PORTS (default 8083) and PROOF_REACH_DNS (default example.com)
#   PROOF_SERVICE_GUEST_URL (override of the guest's health URL)
#   PROOF_HOME_SQL   a command on home that reads SQL from stdin read-only
#   PROOF_POLL_MAX (default 120) and PROOF_POLL_SLEEP (default 5): the supervisor's 30 s ticks
#   PROOF_EPISODE_POLL_MAX (default 360) and PROOF_EPISODE_POLL_SLEEP (default 10): the wait for a transcript
#
# Exit: 0 all steps passed, 1 a step failed (it stopped there), 2 usage.
set -uo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
SELF=$ROOT/scripts/proofs/service-worker.sh
# shellcheck source=scripts/proofs/deploy-plan-scope.sh
. "$ROOT/scripts/proofs/deploy-plan-scope.sh"

SVC_ID=service:podcast-worker
SVC_VMID=service-podcast-worker
SVC_NAME=podcast-worker
SECRET_NAME=podcast-api-key
# tapNameForVMID("service-podcast-worker") (internal/vmmanager/manager.go: "vm-0" +
# the first 11 characters of the lower-cased unpadded base32 of the SHA-256 of
# the id); the selftest recomputes it. PROOF_SERVICE_TAP overrides.
DEFAULT_TAP=vm-0xrl75vfdvk3
DIGEST_CMD=${PROOF_DIGEST_CMD:-$ROOT/scripts/guest-content-digest}
SERVICE_CEILING_FILE=/etc/choir/service-ceiling.json
SERVICE_CATALOG_FILE=/etc/choir/service-catalog.json

MODE=""
OUT=""
STEPS=""
SINCE=""
EXPECT_COMMIT=""
FIRST_DEPLOY=${PROOF_FIRST_DEPLOY:-}
OLD_KEY_FILE=""
MAC_STOPPED=0
FAILED=0

# ------------------------------------------------------------------ output

esc_re() { printf '%s' "$1" | sed 's/[][\.*^$|/&]/\\&/g'; }

REDACT_ARGS_SET=0
REDACT_ARGS=()
# init_redact builds the sed arguments once, in the main shell (redact runs in
# pipelines, where a cache would be lost): a spawn per record line made the selftest take minutes.
init_redact() {
	local a="${PROOF_NODE_A:-}" h="${PROOF_HOME:-}"
	REDACT_ARGS=()
	[ -n "$a" ] && REDACT_ARGS+=(-e "s/$(esc_re "$a")/<node-a>/g")
	[ -n "$h" ] && REDACT_ARGS+=(-e "s/$(esc_re "$h")/<home>/g")
	REDACT_ARGS_SET=1
}
redact() {
	[ "$REDACT_ARGS_SET" = 1 ] || init_redact
	sed -E ${REDACT_ARGS[@]+"${REDACT_ARGS[@]}"} \
		-e 's/[0-9A-Fa-f:]*:[0-9A-Fa-f:]*:[0-9A-Fa-f:.]*/<ip>/g' \
		-e 's/[0-9]{1,3}(\.[0-9]{1,3}){3}/<ip>/g' \
		-e 's/([0-9A-Fa-f]{4})[0-9A-Fa-f]{12,}/<id:\1>/g'
}

out() { printf '%s\n' "$*" | redact; }
now() { date -u +%Y-%m-%dT%H%M%SZ; }
# now_s: epoch seconds; PROOF_CLOCK_CMD names another command (the selftest's steady clock).
now_s() { ${PROOF_CLOCK_CMD:-date +%s}; }
# flat: one line of at most 700 characters, with no spawn (bash 3.2 parameter expansion)
flat() { local v="$*"; v=${v//$'\n'/ }; v=${v//$'\r'/ }; v=${v//$'\t'/ }; printf '%s' "${v:0:700}"; }

usage() {
	sed -n '2,/^set -uo/p' "$SELF" | sed '$d' | sed 's/^# \{0,1\}//'
	exit 2
}

finish() {
	local code=$1
	if [ -n "$OUT" ] && [ -d "$OUT" ]; then
		jq -cn --arg t "$(now)" --argjson ok "$([ "$code" = 0 ] && echo true || echo false)" \
			'{summary:true,time:$t,pass:$ok}' >>"$OUT/result.jsonl"
	fi
	out "RESULT: $([ "$code" = 0 ] && echo PASS || echo FAIL) (exit $code)"
	exit "$code"
}

# record STEP DID EXPECT OBSERVED PASS(true|false|skip): print four lines, append
# a JSON line, stop at the first false.
record() {
	local step=$1 did=$2 exp=$3 obs=$4 pass=$5 label
	case "$pass" in true) label=PASS ;; skip) label=SKIP ;; *) label=FAIL ;; esac
	local fo
	fo=$(flat "$obs")
	# one redaction for the four printed lines, one for the three result fields
	printf 'STEP %s: %s\n  expected: %s\n  observed: %s\n  %s\n' "$step" "$did" "$exp" "$fo" "$label" | redact
	if [ -n "$OUT" ] && [ -d "$OUT" ]; then
		printf '%s\n%s\n%s\n' "$(flat "$did")" "$(flat "$exp")" "$fo" | redact | jq -cRn --arg s "$step" --arg t "$(now)" --arg m "$MODE" --arg p "$pass" \
			'[inputs] as $f | {step:$s,time:$t,mode:$m,did:$f[0],expectation:$f[1],observed:$f[2],pass:($p=="true"),skipped:($p=="skip")}' \
			>>"$OUT/result.jsonl"
	fi
	if [ "$pass" = false ]; then
		FAILED=1
		finish 1
	fi
}

# rec STEP DID EXPECT OBSERVED COND: pass when COND is the word true.
rec() { record "$1" "$2" "$3" "$4" "$([ "$5" = true ] && echo true || echo false)"; }

# ------------------------------------------------------------------ guards

guard_worker_only() {
	case "$1" in
	service:podcast-worker | service-podcast-worker) return 0 ;;
	esac
	out "REFUSED: $(printf '%s' "$1" | cut -c1-40) is not the podcast worker service; this script acts on service:podcast-worker only"
	return 3
}

# A value placed into a remote command: letters, digits and . _ : / = , + @ - only.
safe_word() {
	case "$1" in
	'' | *[!A-Za-z0-9._:/=,+@-]*)
		out "REFUSED: a value with characters outside the safe set was about to go into a remote command"
		return 3
		;;
	esac
	return 0
}

# safe_url: safe_word plus ? & % ~ (a query built here from constants and jq @uri).
safe_url() {
	case "$1" in
	'' | *[!A-Za-z0-9._:/=,+@%?\&~-]*)
		out "REFUSED: a URL with characters outside the safe set was about to go into a remote command"
		return 3
		;;
	esac
	return 0
}

# ------------------------------------------------------------------ remote

SSH_OPTS=(-o BatchMode=yes -o ConnectTimeout=15)

# rsh ROLE TAG BODY [lib]: run BODY as `sh -s` on the host of ROLE (a|home). The
# first line sent is "# TAG: <tag>" (the selftest's fake ssh answers by it). With
# lib the host-internal curl helper is sent ahead: the token header file is read
# on the host by curl and never printed. Returns ssh's status: a failure is
# never an answer.
rsh() {
	local role=$1 tag=$2 body=$3 lib=${4:-} host
	case "$role" in a) host=${PROOF_NODE_A:-} ;; home) host=${PROOF_HOME:-} ;; *) return 2 ;; esac
	[ -n "$host" ] || return 2
	{
		printf '# TAG: %s\n' "$tag"
		[ -n "$lib" ] && cat "$ROOT/scripts/lib/choir_internal.sh"
		printf '%s\n' "$body"
	} | ssh "${SSH_OPTS[@]}" "$host" sh -s 2>/dev/null
}

STATE_DIR=${PROOF_STATE_DIR:-/var/lib/go-choir/vm-state}
# where the host keeps its records: the host's VMCTL_RECORDS_DIR when it sets one
# (name it in PROOF_RECORDS_DIR), else the state directory
RECORDS_DIR=${PROOF_RECORDS_DIR:-$STATE_DIR}
SECRETS_DIR=${PROOF_SECRETS_DIR:-/var/lib/go-choir/service-secrets}
SITE_RECORD=.site-instructions.json
UNIT_VMCTL=${PROOF_UNIT_VMCTL:-go-choir-vmctl}
TAP=${PROOF_SERVICE_TAP:-$DEFAULT_TAP}
CORPUSD=${PROOF_CORPUSD_URL:-http://127.0.0.1:8086}
NODEB_UNITS=${PROOF_NODEB_UNITS:-go-choir-podcast-worker go-choir-podcast-decode}

jqs() { printf '%s' "$1" | jq -r "$2" 2>/dev/null; }

# ---------------------------------------------------------------- readers

host_state() {
	safe_word "$RECORDS_DIR" || return 3
	rsh a host_state "cat '$RECORDS_DIR/$SITE_RECORD'" | jq -c 'if (.vms | type) == "object" then . else error("no vms object") end' 2>/dev/null
}

computers_snapshot() {
	local st
	st=$(host_state) || return 1
	[ -n "$st" ] || return 1
	printf '%s' "$st" | jq -r '.vms | (if all(.[]; type == "object") then . else error("a null record") end) | to_entries[]
		| select((.value.kind // "computer") != "service")
		| "\(.key) \(.value.boot_epoch // 0) \(.value.guest_release // "-") \(.value.phase // "-")"' | LC_ALL=C sort
}

# read_service_status: the worker's status derived from the host record, the
# Firecracker process by its --id and the guest's /health. unknown is true when
# anything could not be read; it is never a "stopped".
read_service_status() {
	local st live pids rc code rec guest_url npids
	st=$(host_state) || st=""
	if [ -z "$st" ]; then
		printf '{"unknown":true,"running":false,"why":"host state unreadable"}\n'
		return 0
	fi
	guest_url=${PROOF_SERVICE_GUEST_URL:-$(printf '%s' "$st" | jq -r --arg v "$SVC_VMID" '.vms[$v].host_url // ""')}
	if [ -n "$guest_url" ]; then safe_word "$guest_url" || guest_url=""; fi
	live=$(rsh a service_live "
vmid='$SVC_VMID'
pids=\$(pgrep -f -- \"--id \$vmid\" 2>/dev/null); rc=\$?
echo \"PGREP rc=\$rc pids=\$(echo \$pids | tr ' ' ',')\"
code=none
if [ -n '$guest_url' ]; then code=\$(curl -s -o /dev/null --max-time 5 -w '%{http_code}' '$guest_url/health' 2>/dev/null || echo err); fi
echo \"HEALTH \$code\"
") || live=""
	pids=$(printf '%s\n' "$live" | sed -n 's/^PGREP rc=\([0-9]*\) pids=\(.*\)$/\2/p' | head -1)
	rc=$(printf '%s\n' "$live" | sed -n 's/^PGREP rc=\([0-9]*\) pids=.*$/\1/p' | head -1)
	code=$(printf '%s\n' "$live" | sed -n 's/^HEALTH \(.*\)$/\1/p' | head -1)
	npids=$(printf '%s' "$pids" | tr ',' '\n' | grep -c . || true)
	rec=$(printf '%s' "$st" | jq -c --arg v "$SVC_VMID" --arg id "$SVC_ID" --arg rc "${rc:-x}" --arg pids "$pids" \
		--arg np "$npids" --arg code "${code:-x}" '
		(.vms[$v] // null) as $r
		| ($rc == "0" or $rc == "1") as $readable
		| {kind:"service",
		   unknown: (($readable | not) or ($rc == "0" and ($np|tonumber) != 1) or ($code == "x")),
		   running: ($rc == "0" and ($np|tonumber) == 1),
		   healthy: ($code == "200"),
		   boot_epoch: ($r.boot_epoch // 0),
		   obeyed_epoch: (.epochs[$id] // 0),
		   running_image: (if $rc == "0" and ($np|tonumber) == 1 then ($r.service.launch.image_id // "") else "" end),
		   launch_secrets: ($r.service.launch.secrets // null),
		   stopped_at: (.stop_floor[$id] // 0),
		   phase: ($r.phase // "none"),
		   pid: (if ($np|tonumber) == 1 then ($pids|tonumber) else 0 end)}') || rec=""
	if [ -z "$rec" ]; then
		printf '{"unknown":true,"running":false,"why":"status not derivable"}\n'
		return 0
	fi
	printf '%s\n' "$rec"
}

service_guest_url() {
	local st
	if [ -n "${PROOF_SERVICE_GUEST_URL:-}" ]; then printf '%s' "$PROOF_SERVICE_GUEST_URL"; return 0; fi
	st=$(host_state) || return 1
	printf '%s' "$st" | jq -r --arg v "$SVC_VMID" '.vms[$v].host_url // empty'
}

# tap_rules: the rules that name the tap in the four tables, "TABLE rule",
# sorted. Each table must answer (RC 0): a table that failed is not "no rules".
tap_rules() {
	local raw
	safe_word "$TAP" || return 3
	raw=$(rsh a tap_rules "
for spec in 'v4filter iptables -S' 'v4nat iptables -t nat -S' 'v6filter ip6tables -S' 'v6nat ip6tables -t nat -S'; do
  set -- \$spec; name=\$1; shift
  o=\$(\"\$@\" 2>&1); rc=\$?
  echo \"RC \$name \$rc\"
  printf '%s\n' \"\$o\" | grep -F -- '$TAP' | sed \"s/^/R \$name /\"
done
echo END
") || return 1
	[ "$(printf '%s\n' "$raw" | grep -c '^RC .* 0$')" = 4 ] && [ "$(printf '%s\n' "$raw" | grep -c '^RC ')" = 4 ] || return 1
	printf '%s\n' "$raw" | sed -n 's/^R //p' | LC_ALL=C sort
}

# reach_ask URL QUERY: JSON from the guest's /reach, asked from Node A.
reach_ask() {
	safe_word "$1" || return 3
	safe_url "?$2" || return 3
	rsh a reach "curl -s --max-time 40 '$1/reach?$2'" | jq -c 'if type == "object" then . else error("not an object") end' 2>/dev/null
}

# reach_verdict JSON SECTION TARGET WANT: true only when the answer holds that
# target under that section with exactly the wanted value (a missing key is not false).
reach_verdict() {
	printf '%s' "$1" | jq -e --arg s "$2" --arg t "$3" --argjson w "$4" '(.[$s] | type) == "object" and (.[$s] | has($t)) and .[$s][$t] == $w' >/dev/null 2>&1
}

supervisor_log() { # SINCE
	safe_word "$UNIT_VMCTL" || return 3
	[ -n "$1" ] || return 2
	rsh home sup_log "journalctl -u '$UNIT_VMCTL' --since \"$1\" --no-pager -o short-iso 2>/dev/null | grep -E 'SERVICE-(HELD|IMAGE-WAIT|SECRET-WAIT)'; true"
}

# held_row: prints held or free; fails if unreadable. The only statement sent is
# the constant SELECT, to one plain command named in PROOF_HOME_SQL.
held_row() {
	[ -n "${PROOF_HOME_SQL:-}" ] || return 1
	local row sql="SELECT name, held_at IS NOT NULL, held_reason FROM service_state WHERE name = '$SVC_NAME'"
	case "$PROOF_HOME_SQL" in
	*[\;\&\|\`\$\<\>\"\'\\]* | *$'\n'*) out "REFUSED: PROOF_HOME_SQL holds a shell operator, quote or newline"; return 3 ;;
	esac
	row=$(rsh home held_row "printf '%s\n' \"$sql\" | $PROOF_HOME_SQL") || return 1
	case "$row" in
	"$SVC_NAME|t|"*) echo held ;;
	"$SVC_NAME|f|"* | "") echo free ;;
	*) return 1 ;;
	esac
}

placements_json() {
	rsh home placements "choir_internal_curl 'http://127.0.0.1:8083/internal/vmctl/placements' -fsS --max-time 30" lib | jq -c 'if (.placements | type) == "array" and (.sites | type) == "array" then . else error("not a placements answer") end' 2>/dev/null
}

# key_state: prints "PRESENT dirowner dirmode fileowner filemode size mtime inode"
# (no content, no hash) or ABSENT, and only when stat itself said "No such file
# or directory"; every other failure (ssh, permission, an odd line) returns 1.
key_state() {
	local raw
	safe_word "$SECRETS_DIR" || return 3
	raw=$(rsh a key_file "
export LC_ALL=C
d='$SECRETS_DIR/$SVC_NAME'; f=\"\$d/$SECRET_NAME\"
ds=\$(stat -c '%U %a' \"\$d\" 2>/dev/null) || ds=''
fs=\$(stat -c '%U %a %s %Y %i' \"\$f\" 2>&1); rc=\$?
if [ \$rc -eq 0 ]; then [ -n \"\$ds\" ] || exit 1; echo \"PRESENT \$ds \$fs\"
else case \"\$fs\" in *'No such file or directory'*) echo ABSENT ;; *) exit 1 ;; esac; fi
") || return 1
	case "$raw" in
	ABSENT) echo ABSENT ;;
	PRESENT\ *) printf '%s\n' "$raw" | grep -E '^PRESENT [a-z0-9_-]+ [0-7]+ [a-z0-9_-]+ [0-7]+ [0-9]+ [0-9]+ [0-9]+$' ;;
	*) return 1 ;;
	esac
}

# key_modes_ok STATE: directory root 0700, file root 0400, size above zero.
key_modes_ok() {
	printf '%s' "$1" | awk '$1=="PRESENT" && $2=="root" && $3=="700" && $4=="root" && $5=="400" && $6>0 {ok=1} END{exit ok?0:1}'
}

# nodeb_units_state: "stopped" when every named unit is inactive, failed or not
# found; "running" when one is active or activating; failure when unreadable.
nodeb_units_state() {
	local raw u n=0 bad=0 want
	for u in $NODEB_UNITS; do safe_word "$u" || return 3; n=$((n + 1)); done
	raw=$(rsh home nodeb_units "
for u in $NODEB_UNITS; do
  o=\$(systemctl show \"\$u\" -p ActiveState -p LoadState 2>/dev/null) || { echo \"UNIT \$u ERROR\"; continue; }
  echo \"UNIT \$u \$(echo \$o | tr '\n' ' ')\"
done
") || return 1
	want=$n
	[ "$(printf '%s\n' "$raw" | grep -c '^UNIT ')" = "$want" ] || return 1
	if printf '%s\n' "$raw" | grep -q 'ERROR'; then return 1; fi
	if [ "$(printf '%s\n' "$raw" | grep -Ec 'ActiveState=(inactive|failed)')" = "$want" ]; then echo stopped; return 0; fi
	if printf '%s\n' "$raw" | grep -Eq 'ActiveState=(active|activating|reloading|deactivating)'; then echo running; return 0; fi
	return 1
}

# episodes_snapshot: the platform's list of episodes (every one, with has_transcript),
# read on home from corpusd with the host credential: GET .../operator/podcasts/episodes
# (internal/platform/podcast_handlers.go HandlePodcastEpisodes, the route the
# public /api/platform/operator/podcasts/episodes forwards to; the public one wants
# an operator key this script does not hold). Prints the JSON or fails.
EPISODES_PATH=/internal/platform/operator/podcasts/episodes
TRANSCRIPT_PATH=/internal/platform/podcast-transcript
episodes_snapshot() {
	local u="$CORPUSD$EPISODES_PATH?limit=500"
	safe_url "$u" || return 3
	rsh home episode_list "choir_internal_curl '$u' -fsS --max-time 30" lib | jq -c '
		if (.episodes | type) == "array" and all(.episodes[]; (.episode_id | type) == "string" and (.feed_url | type) == "string" and (.guid | type) == "string" and (.has_transcript | type) == "boolean") then . else error("not an episode list") end' 2>/dev/null
}

# transcript_of FEED GUID: the stored transcript through corpusd
# (HandlePodcastTranscript, GetPodcastTranscriptFor: a featured feed's stored one).
transcript_of() {
	local f g u
	f=$(jq -rn --arg v "$1" '$v | @uri') && g=$(jq -rn --arg v "$2" '$v | @uri') || return 1
	u="$CORPUSD$TRANSCRIPT_PATH?feed=$f&guid=$g"
	safe_url "$u" || return 3
	rsh home transcript "choir_internal_curl '$u' -fsS --max-time 30" lib | jq -c 'if (.blocks | type) == "array" and all(.blocks[]; (.end | type) == "number") then . else error("not a transcript") end' 2>/dev/null
}

# vm_peak_kb PID: VmHWM of the Firecracker process (the VM's peak resident memory
# on the host: an upper bound for the worker inside it, not the worker alone).
vm_peak_kb() {
	local raw
	case "$1" in '' | *[!0-9]*) return 3 ;; esac
	raw=$(rsh a vm_mem "grep -E '^VmHWM:' /proc/$1/status") || return 1
	printf '%s\n' "$raw" | sed -n 's/^VmHWM:[[:space:]]*\([0-9][0-9]*\) kB$/\1/p' | head -1 | grep -E '^[0-9]+$'
}

# data_identity: inode and size of the service's data image.
data_identity() {
	local raw
	safe_word "$STATE_DIR" || return 3
	raw=$(rsh a data_img "stat -c 'DATA inode=%i size=%s' '$STATE_DIR/$SVC_VMID/data.img'") || return 1
	printf '%s\n' "$raw" | grep -E '^DATA inode=[0-9]+ size=[0-9]+$'
}

# --------------------------------------------------------------- assertions

COMPUTERS_BASE=""
expect_computers() { printf '%s' "${PROOF_EXPECT_COMPUTERS:-6}"; }

assert_computers_same() {
	local step=$1 when=$2 snap diff n
	[ -f "$OUT/base.computers" ] || { record "$step" "computers $when" "a step 0 baseline" "no baseline file" false; return; }
	COMPUTERS_BASE=$(cat "$OUT/base.computers")
	snap=$(computers_snapshot) || snap=""
	if [ -z "$snap" ]; then
		record "$step" "the six computers $when" "readable" "the host state could not be read" false
		return
	fi
	n=$(printf '%s\n' "$snap" | grep -c .)
	diff=$(diff <(printf '%s\n' "$COMPUTERS_BASE") <(printf '%s\n' "$snap") || true)
	if [ -z "$diff" ] && [ "$n" = "$(expect_computers)" ]; then
		record "$step" "the six computers $when" "same boot epoch and running release as step 0, count $(expect_computers)" "unchanged, count $n" true
	else
		record "$step" "the six computers $when" "same boot epoch and running release as step 0, count $(expect_computers)" "count $n; changed: $diff" false
	fi
}

STATUS=""
poll_status() {
	local filter=$1 i=0 max=${PROOF_POLL_MAX:-120}
	while [ "$i" -lt "$max" ]; do
		STATUS=$(read_service_status)
		if printf '%s' "$STATUS" | jq -e "$filter" >/dev/null 2>&1; then return 0; fi
		i=$((i + 1))
		sleep "${PROOF_POLL_SLEEP:-5}"
	done
	return 1
}

status_line() {
	jqs "$STATUS" '"running=\(.running) unknown=\(.unknown // false) healthy=\(.healthy) boot_epoch=\(.boot_epoch) obeyed=\(.obeyed_epoch) image=\(.running_image) phase=\(.phase)"'
}

# mutating STEP WHAT: the guard every mutating act goes through.
mutating() {
	guard_worker_only "$SVC_ID" || finish 3
	out "ACT: $2"
	assert_computers_same "$1" "before: $2"
}

restart_controller() {
	safe_word "$UNIT_VMCTL" || finish 3
	case "$UNIT_VMCTL" in *vmctl*) ;; *) out "REFUSED: the unit to restart must be a vmctl unit"; finish 3 ;; esac
	rsh a ctl_restart_a "systemctl restart '$UNIT_VMCTL'"
}

kill_service_pid() {
	guard_worker_only "$SVC_VMID" || return 3
	case "$1" in '' | *[!0-9]*) return 3 ;; esac
	rsh a kill_service "
vmid='$SVC_VMID'; pid='$1'
pids=\$(pgrep -f -- \"--id \$vmid\" 2>/dev/null)
[ \"\$pids\" = \"\$pid\" ] || { echo MISMATCH; exit 1; }
kill -KILL \"\$pid\" && echo KILLED
" | grep -q KILLED
}

# check_reach STEP: two questions from inside the guest. The allowed targets
# (public 443 and 80, the platform's name, DNS) must answer true, the denied ones
# false; every named target must be in the answer (F2). The probe image takes at
# most eight targets a call, so the two sets are two calls.
check_reach() {
	local step=$1 url a d allow deny hp dnsn q t n bad="" got ans_a ans_d ports nallow ndeny
	allow=${PROOF_REACH_ALLOW_TCP:-}
	deny=${PROOF_REACH_DENY_TCP:-}
	ports=${PROOF_REACH_HOST_PORTS:-8083}
	dnsn=${PROOF_REACH_DNS:-example.com}
	nallow=$(printf '%s' "$allow" | tr ',' '\n' | grep -c . || true)
	ndeny=$(printf '%s' "$deny" | tr ',' '\n' | grep -c . || true)
	if [ "$nallow" -lt 3 ] || [ "$ndeny" -lt 4 ]; then
		record "$step" "reach probe from inside the guest" "at least 3 allowed and 4 denied tcp targets named, host ports and a DNS name" "allowed $nallow, denied $ndeny" false
		return
	fi
	if [ $((nallow + 1)) -gt 8 ] || [ $((ndeny + $(printf '%s' "$ports" | tr ',' '\n' | grep -c . || true))) -gt 8 ]; then
		record "$step" "reach probe from inside the guest" "at most eight targets a call (the probe's limit)" "allowed $nallow, denied $ndeny, host ports $ports" false
		return
	fi
	url=$(service_guest_url) || url=""
	[ -n "$url" ] || { record "$step" "reach probe from inside the guest" "the guest's health URL" "unknown (set PROOF_SERVICE_GUEST_URL)" false; return; }
	q="dns=$dnsn"
	for t in $(printf '%s' "$allow" | tr ',' ' '); do q="$q&tcp=$t"; done
	ans_a=$(reach_ask "$url" "$q") || ans_a=""
	q=""
	for t in $(printf '%s' "$deny" | tr ',' ' '); do q="${q:+$q&}tcp=$t"; done
	for t in $(printf '%s' "$ports" | tr ',' ' '); do q="$q&gw=$t"; done
	ans_d=$(reach_ask "$url" "$q") || ans_d=""
	if [ -z "$ans_a" ] || [ -z "$ans_d" ]; then
		record "$step" "reach probe from inside the guest" "two decoded answers" "no answer or not JSON (allowed: ${ans_a:-none}; denied: ${ans_d:-none})" false
		return
	fi
	got=0
	reach_verdict "$ans_a" dns "$dnsn" true && got=$((got + 1)) || bad="$bad dns:$dnsn"
	for t in $(printf '%s' "$allow" | tr ',' ' '); do reach_verdict "$ans_a" tcp "$t" true && got=$((got + 1)) || bad="$bad allow:$t"; done
	for t in $(printf '%s' "$deny" | tr ',' ' '); do reach_verdict "$ans_d" tcp "$t" false && got=$((got + 1)) || bad="$bad deny:$t"; done
	for t in $(printf '%s' "$ports" | tr ',' ' '); do reach_verdict "$ans_d" gw "$t" false && got=$((got + 1)) || bad="$bad hostport:$t"; done
	n=$((1 + nallow + ndeny + $(printf '%s' "$ports" | tr ',' '\n' | grep -c . || true)))
	if [ -z "$bad" ] && [ "$got" = "$n" ]; then
		record "$step" "reach probe from inside the guest" "$n targets answered as declared (allowed true, denied false)" "all $n as declared" true
	else
		record "$step" "reach probe from inside the guest" "$n targets answered as declared (allowed true, denied false)" "wrong or missing:$bad; allowed answer: $ans_a; denied answer: $ans_d" false
	fi
}

# check_rules STEP baseline|compare|expected: the tap's rules in four tables.
check_rules() {
	local step=$1 mode=$2 rules n exp
	rules=$(tap_rules) || rules=""
	n=$(printf '%s\n' "$rules" | grep -c .)
	if [ "$n" = 0 ]; then
		record "$step" "the service tap's firewall rules" "a non-empty dump naming the tap, all four tables answering" "no rule names the tap, or a table did not answer" false
		return
	fi
	printf '%s\n' "$rules" | redact >"$OUT/rules.$step.txt"
	case "$mode" in
	expected)
		exp=${PROOF_EXPECT_RULES:-}
		if [ -z "$exp" ] || [ ! -r "$exp" ]; then
			record "$step" "the service tap's rules against the compiled set" "PROOF_EXPECT_RULES names a readable file of the compiled set" "not named: the dump alone proves nothing" false
			return
		fi
		if [ "$rules" = "$(LC_ALL=C sort "$exp")" ]; then
			printf '%s\n' "$rules" >"$OUT/base.rules"
			record "$step" "the service tap's rules against the compiled set" "equal to the compiled set" "equal, $n rules" true
		else
			record "$step" "the service tap's rules against the compiled set" "equal to the compiled set" "differ: $(diff <(LC_ALL=C sort "$exp") <(printf '%s\n' "$rules") | head -6)" false
		fi ;;
	compare)
		if [ ! -f "$OUT/base.rules" ]; then
			record "$step" "the service tap's firewall rules" "step 2's dump" "no baseline: run step 2 first" false
			return
		fi
		if [ "$rules" = "$(cat "$OUT/base.rules")" ]; then
			record "$step" "the service tap's firewall rules" "equal to step 2's dump" "equal, $n rules" true
		else
			record "$step" "the service tap's firewall rules" "equal to step 2's dump" "differ: $(diff <(cat "$OUT/base.rules") <(printf '%s\n' "$rules") | head -6)" false
		fi ;;
	baseline)
		printf '%s\n' "$rules" >"$OUT/base.rules"
		record "$step" "the service tap's firewall rules" "dumped as the baseline" "$n rules" true ;;
	esac
}

# check_key STEP: the key file's owner and modes (no content).
KEYSTATE=""
check_key() {
	local step=$1
	KEYSTATE=$(key_state) || KEYSTATE=""
	if [ -z "$KEYSTATE" ]; then
		record "$step" "looked at the key file on Node A" "an answer: present with its modes, or absent" "unreadable (an error is not absence)" false
		return 1
	fi
	if [ "$KEYSTATE" = ABSENT ]; then return 2; fi
	if key_modes_ok "$KEYSTATE"; then
		record "$step" "looked at the key file on Node A" "root-owned 0400 in a root 0700 directory, not empty" "$(printf '%s' "$KEYSTATE" | awk '{print "dir "$2" "$3", file "$4" "$5", "$6" bytes"}')" true
		return 0
	fi
	record "$step" "looked at the key file on Node A" "root-owned 0400 in a root 0700 directory, not empty" "$(printf '%s' "$KEYSTATE" | awk '{print "dir "$2" "$3", file "$4" "$5", "$6" bytes"}')" false
}

# pending_ids SNAPSHOT: the ids of episodes with no transcript, as a JSON array.
pending_ids() { printf '%s' "$1" | jq -c '[.episodes[] | select(.has_transcript == false) | .episode_id]'; }

# await_transcript STEP BASEFILE: poll the platform's list until an episode that is
# in BASEFILE's pending set has a transcript. Sets DONE_ID, DONE_FEED, DONE_GUID,
# WALL (seconds from the baseline's time to the look that saw it).
DONE_ID="" DONE_FEED="" DONE_GUID="" WALL=0
await_transcript() {
	local step=$1 base=$2 i=0 max=${PROOF_EPISODE_POLL_MAX:-360} snap pend t0 hit
	[ -f "$base" ] && [ -f "$base.time" ] || { record "$step" "waited for a transcript" "a pending set recorded first" "missing $(basename "$base")" false; return 1; }
	pend=$(cat "$base")
	t0=$(cat "$base.time")
	DONE_ID="" 
	while [ "$i" -lt "$max" ]; do
		snap=$(episodes_snapshot) || snap=""
		if [ -n "$snap" ]; then
			hit=$(printf '%s' "$snap" | jq -c --argjson p "$pend" '[.episodes[] | select(.has_transcript == true and (.episode_id as $e | $p | index($e) != null))] | first // empty' 2>/dev/null) || hit=""
			if [ -n "$hit" ]; then
				DONE_ID=$(jqs "$hit" '.episode_id'); DONE_FEED=$(jqs "$hit" '.feed_url'); DONE_GUID=$(jqs "$hit" '.guid')
				WALL=$(( $(now_s) - t0 ))
				return 0
			fi
		fi
		i=$((i + 1))
		sleep "${PROOF_EPISODE_POLL_SLEEP:-10}"
	done
	return 1
}

# measure_transcript STEP: audio seconds of DONE_ID's transcript (the end of its
# last block), real-time factor and the VM's peak memory: decoded numbers above zero.
measure_transcript() {
	local step=$1 tr audio peak pid st rtf src
	tr=$(transcript_of "$DONE_FEED" "$DONE_GUID") || tr=""
	audio=$(jqs "$tr" '[.blocks[].end] | max // 0')
	src=$(jqs "$tr" '.source // "?"')
	st=$(read_service_status)
	pid=$(jqs "$st" '.pid')
	peak=$(vm_peak_kb "$pid") || peak=""
	if [ -n "$tr" ] && [ "$(jqs "$tr" '.blocks | length')" -gt 0 ] 2>/dev/null && awk -v a="${audio:-0}" -v w="$WALL" -v p="${peak:-0}" 'BEGIN{exit (a>0 && w>0 && p>0)?0:1}'; then
		rtf=$(awk -v a="$audio" -v w="$WALL" 'BEGIN{printf "%.1f", a/w}')
		record "$step" "read the transcript the worker posted" "segments, audio seconds, wall seconds and peak memory all above zero" \
			"episode $DONE_ID, engine $src, audio ${audio} s, wall <= ${WALL} s (from the pending list to the look that saw it; an upper bound that includes the worker's poll wait), factor >= ${rtf}x, VM process peak $((peak / 1024)) MiB (host side, the whole VM)" true
	else
		record "$step" "read the transcript the worker posted" "segments, audio seconds, wall seconds and peak memory all above zero" \
			"episode ${DONE_ID:-none}: transcript '${tr:+decoded}', audio ${audio:-none}, wall $WALL, peak '${peak:-unreadable}'" false
	fi
}

# preconditions STEP: the declaration, read from home's catalog and Node A's ceiling.
CATALOG_IMAGE=""
step_preconditions() {
	local step=$1 cat ceil img_c img_s site sid pj st sec reach
	cat=$(rsh home read_catalog "cat '$SERVICE_CATALOG_FILE'" | jq -c --arg n "$SVC_NAME" '.services[]? | select(.name == $n)' 2>/dev/null) || cat=""
	[ -n "$cat" ] || record "$step" "checked the declaration" "home's catalog names $SVC_NAME" "not declared (or the catalog is unreadable)" false
	ceil=$(rsh a read_ceiling "cat '$SERVICE_CEILING_FILE'" | jq -c --arg n "$SVC_NAME" '.services[$n] // empty' 2>/dev/null) || ceil=""
	[ -n "$ceil" ] || record "$step" "checked the site's ceiling file" "Node A's ceiling names $SVC_NAME" "not declared on Node A (or unreadable)" false
	img_c=$(jqs "$cat" '.image'); img_s=$(jqs "$ceil" '.image'); site=$(jqs "$cat" '.site')
	if [ -n "$img_c" ] && [ "$img_c" = "$img_s" ]; then
		record "$step" "compared home's declared image with the site's ceiling" "the same image id" "equal $img_c; placed at $site" true
	else
		record "$step" "compared home's declared image with the site's ceiling" "the same image id" "home=$img_c site=$img_s" false
	fi
	CATALOG_IMAGE=$img_c
	sec=$(jqs "$ceil" '.secrets | if type == "array" then join(",") else "none" end')
	reach=$(jqs "$ceil" 'if (.reach | type) == "array" or (.reach | type) == "object" then (.reach | length) else 0 end')
	if [ "$sec" = "$SECRET_NAME" ] && [ "${reach:-0}" -gt 0 ] 2>/dev/null; then
		record "$step" "read the secret names and the reach in the ceiling" "secrets [$SECRET_NAME] and a non-empty reach" "secrets [$sec], reach entries $reach" true
	else
		record "$step" "read the secret names and the reach in the ceiling" "secrets [$SECRET_NAME] and a non-empty reach" "secrets [$sec], reach entries ${reach:-0}" false
	fi
	sid=$(rsh a site_id "cat /etc/choir/site-id" | tr -d ' \r\n') || sid=""
	if [ -n "$sid" ] && [ "$sid" = "$site" ]; then
		record "$step" "compared Node A's own site id with the catalog's site" "equal" "equal $sid" true
	else
		record "$step" "compared Node A's own site id with the catalog's site" "equal" "node a says '${sid:-unreadable}', the catalog says '$site'" false
	fi
	pj=$(placements_json) || pj=""
	st=$(printf '%s' "$pj" | jq -r --arg s "$site" '[.sites[]? | select(.site_id == $s)] | if length == 1 then .[0].state else "none" end' 2>/dev/null) || st=""
	if [ "$st" = active ] && [ "$site" != "$(printf '%s' "$pj" | jq -r '.site_id // ""' 2>/dev/null)" ]; then
		record "$step" "read the site's state in home's sites table" "active, and not home itself" "$site is active" true
	else
		record "$step" "read the site's state in home's sites table" "active, and not home itself" "state '${st:-unreadable}' for $site" false
	fi
}

# ------------------------------------------------------------------- steps

step_0() {
	local snap n plan hdr c us snapj
	guard_worker_only "$SVC_ID" || finish 3
	snap=$(computers_snapshot) || snap=""
	n=$(printf '%s\n' "$snap" | grep -c .)
	if [ -z "$snap" ] || [ "$n" != "$(expect_computers)" ]; then
		record 0 "recorded each computer's boot epoch and running release" "$(expect_computers) computers readable on Node A" "count $n$([ -z "$snap" ] && echo '; the host state is unreadable')" false
	fi
	printf '%s\n' "$snap" >"$OUT/base.computers"
	record 0 "recorded each computer's boot epoch and running release" "$(expect_computers) computers" "$(printf '%s\n' "$snap" | tr '\n' ';')" true
	if plan=$(deploy_plan_clear); then
		record 0 "read the refresh plan" "no Node A computer in the plan, none in flight (home-only entries are information)" "$plan" true
	else
		record 0 "read the refresh plan" "no Node A computer in the plan, none in flight (home-only entries are information)" "${plan:-unreadable}" false
	fi
	if check_key 0; then
		printf '%s\n' "$KEYSTATE" >"$OUT/base.key"
	elif [ "$?" = 2 ]; then
		record 0 "looked at the key file on Node A" "present (the lead placed it)" "absent" false
	fi
	us=$(nodeb_units_state) || us=""
	rec 0 "read Node B's host unit(s) of the podcast worker" "all inactive, failed or not found (stopped for the window)" "${us:-unreadable}: $NODEB_UNITS" "$([ "$us" = stopped ] && echo true || echo false)"
	rec 0 "the Mac worker" "stopped by the lead (--mac-worker-stopped; an attestation, nothing here observes it)" "$([ "$MAC_STOPPED" = 1 ] && echo attested || echo 'not attested')" "$([ "$MAC_STOPPED" = 1 ] && echo true || echo false)"
	snapj=$(episodes_snapshot) || snapj=""
	if [ -z "$snapj" ]; then
		record 0 "read the platform's list of episodes" "a decoded list" "unreadable" false
	fi
	pending_ids "$snapj" >"$OUT/base.pending"
	now_s >"$OUT/base.pending.time"
	c=$(jqs "$snapj" '[.episodes[] | select(.has_transcript == false)] | length')
	rec 0 "recorded the episodes that need a transcript" "at least one (the worker has something to do)" "$c pending of $(jqs "$snapj" '.episodes | length')" "$([ "${c:-0}" -gt 0 ] 2>/dev/null && echo true || echo false)"
	if [ -n "${CHOIR_HOST:-}" ] && [ -n "$EXPECT_COMMIT" ]; then
		hdr=$(curl -sI --max-time 20 "$CHOIR_HOST/health" 2>/dev/null | tr -d '\r' | awk 'tolower($1)=="x-choir-build-commit:" {print $2}' | head -1)
		c=false
		case "$hdr" in "$EXPECT_COMMIT"*) c=true ;; esac
		case "$EXPECT_COMMIT" in "$hdr"*) [ -n "$hdr" ] && c=true ;; esac
		record 0 "read the deployed commit from the public health header" "$EXPECT_COMMIT" "${hdr:-none}" "$c"
	fi
}

step_1() {
	local pl epoch t0 t1
	# BootEpoch 1 is the first start after the declaring deploy; a later run finds the service
	# past it, so epoch 1 is required only with --first-deploy. The baseline is written either way.
	local EPOCH_TEST EPOCH_WORD
	if [ -n "$FIRST_DEPLOY" ]; then EPOCH_TEST="== 1"; EPOCH_WORD="1 (first-deploy mode)"; else EPOCH_TEST=">= 1"; EPOCH_WORD=">= 1 (later-run mode)"; fi
	out "step 1 mode: $([ -n "$FIRST_DEPLOY" ] && echo first-deploy || echo later-run)"
	step_preconditions 1
	pl=$(placements_json | jq -c --arg id "$SVC_ID" '[.placements[]? | select(.computer_id == $id)] | first // empty' 2>/dev/null) || pl=""
	[ -n "$pl" ] || record 1 "read the worker's placement through home" "a placement row" "none" false
	epoch=$(jqs "$pl" '.epoch')
	t0=$(now_s)
	if poll_status ".running == true and (.unknown // false) == false and .healthy == true and .boot_epoch $EPOCH_TEST and .obeyed_epoch == ${epoch:-0} and .running_image == \"$CATALOG_IMAGE\" and (.launch_secrets == [\"$SECRET_NAME\"])"; then
		t1=$(now_s)
		record 1 "waited for the worker to be healthy" "healthy, the declared image, BootEpoch $EPOCH_WORD, ObeyedEpoch ${epoch:-?}, the launch record names [$SECRET_NAME]" "$(status_line); first boot to healthy within $((t1 - t0)) s of this look" true
	else
		record 1 "waited for the worker to be healthy" "healthy, the declared image, BootEpoch $EPOCH_WORD, ObeyedEpoch ${epoch:-?}, the launch record names [$SECRET_NAME]" "$(status_line); launch secrets $(jqs "$STATUS" '.launch_secrets')" false
	fi
	printf '%s\n' "$STATUS" >"$OUT/base.service"
	assert_computers_same 1 "after the deploy"
}

load_service_base() {
	[ -f "$OUT/base.service" ] || record "$1" "loaded the service baseline" "step 1's baseline file" "missing: run step 1 first" false
	SBASE=$(cat "$OUT/base.service")
	SBASE_EPOCH=$(jqs "$SBASE" '.boot_epoch')
	SBASE_IMAGE=$(jqs "$SBASE" '.running_image')
	SBASE_PID=$(jqs "$SBASE" '.pid')
}

step_2() {
	load_service_base 2
	check_rules 2 expected
	check_reach 2
	assert_computers_same 2 "after the rule and reach reads"
}

step_3() {
	load_service_base 3
	if await_transcript 3 "$OUT/base.pending"; then
		measure_transcript 3
	else
		record 3 "waited for a pending episode to have a transcript" "one of step 0's pending episodes transcribed within the bound" "none seen in $(( ${PROOF_EPISODE_POLL_MAX:-360} * ${PROOF_EPISODE_POLL_SLEEP:-10} )) s (or the list was unreadable)" false
	fi
	assert_computers_same 3 "after the first transcript"
}

step_4() {
	load_service_base 4
	mutating 4 "restart Node A's controller (the vmctl unit)"
	restart_controller >/dev/null 2>&1 || true
	# the site's 30 s window after a restart: poll until it answers
	poll_status ".running == true and (.unknown // false) == false and .healthy == true" || true
	if [ "$(jqs "$STATUS" '.pid')" = "$SBASE_PID" ] && [ "$(jqs "$STATUS" '.boot_epoch')" = "$SBASE_EPOCH" ] && [ "$(jqs "$STATUS" '.running_image')" = "$SBASE_IMAGE" ] && [ "$(jqs "$STATUS" '.running')" = true ] && [ "$(jqs "$STATUS" '.unknown // false')" = false ]; then
		record 4 "restarted Node A's controller" "same Firecracker pid, same BootEpoch ($SBASE_EPOCH), same image" "$(status_line) pid_same=true" true
	else
		record 4 "restarted Node A's controller" "same Firecracker pid, same BootEpoch ($SBASE_EPOCH), same image" "$(status_line) base_pid_match=$([ "$(jqs "$STATUS" '.pid')" = "$SBASE_PID" ] && echo true || echo false)" false
	fi
	check_rules 4 compare
	assert_computers_same 4 "after the controller restart"
}

step_5() {
	local pid want id0 id1 t0 t1 snapj
	load_service_base 5
	STATUS=$(read_service_status)
	if [ "$(jqs "$STATUS" '.running')" != true ] || [ "$(jqs "$STATUS" '.unknown // false')" != false ] || [ "$(jqs "$STATUS" '.healthy')" != true ]; then
		record 5 "read the worker before the kill" "running and healthy" "$(status_line)" false
	fi
	SBASE_EPOCH=$(jqs "$STATUS" '.boot_epoch')
	pid=$(jqs "$STATUS" '.pid')
	id0=$(data_identity) || id0=""
	[ -n "$id0" ] || record 5 "read the data image before the kill" "its inode and size" "unreadable" false
	mutating 5 "kill the worker's Firecracker (pid read just now)"
	t0=$(now_s)
	if kill_service_pid "$pid"; then
		record 5 "killed the worker's Firecracker" "the one process of the worker was killed" "killed" true
	else
		record 5 "killed the worker's Firecracker" "the one process of the worker was killed" "refused or not the one process" false
	fi
	want=$((SBASE_EPOCH + 1))
	if poll_status ".running == true and (.unknown // false) == false and .healthy == true and .boot_epoch == $want"; then
		t1=$(now_s)
		record 5 "waited for the supervisor's restart" "BootEpoch $want, healthy, same image" "$(status_line); healthy $((t1 - t0)) s after the kill" true
	else
		record 5 "waited for the supervisor's restart" "BootEpoch $want, healthy" "$(status_line)" false
	fi
	rec 5 "compared the image" "the declared image still" "$(jqs "$STATUS" '.running_image')" "$([ "$(jqs "$STATUS" '.running_image')" = "$SBASE_IMAGE" ] && echo true || echo false)"
	id1=$(data_identity) || id1=""
	rec 5 "read the data image after the restart" "the same file ($id0): not recreated, so the models and the spool were not deleted" "${id1:-unreadable}" "$([ -n "$id1" ] && [ "$id1" = "$id0" ] && echo true || echo false)"
	snapj=$(episodes_snapshot) || snapj=""
	[ -n "$snapj" ] || record 5 "read the platform's list after the restart" "a decoded list" "unreadable" false
	pending_ids "$snapj" >"$OUT/base.pending.5"
	now_s >"$OUT/base.pending.5.time"
	rec 5 "recorded the episodes that need a transcript" "at least one for the next episode" "$(jqs "$snapj" '[.episodes[] | select(.has_transcript == false)] | length') pending" "$([ "$(jqs "$snapj" '[.episodes[] | select(.has_transcript == false)] | length')" -gt 0 ] 2>/dev/null && echo true || echo false)"
	if await_transcript 5 "$OUT/base.pending.5"; then
		measure_transcript 5
	else
		record 5 "waited for the next episode" "an episode pending after the restart transcribed within the bound" "none seen (or the list was unreadable)" false
	fi
	printf '%s\n' "$STATUS" >"$OUT/base.service"
	assert_computers_same 5 "after the kill"
}

step_6() {
	local plan
	load_service_base 6
	STATUS=$(read_service_status)
	if [ "$(jqs "$STATUS" '.boot_epoch')" = "$SBASE_EPOCH" ] && [ "$(jqs "$STATUS" '.running_image')" = "$SBASE_IMAGE" ] && [ "$(jqs "$STATUS" '.running')" = true ] && [ "$(jqs "$STATUS" '.unknown // false')" = false ] && [ "$(jqs "$STATUS" '.healthy')" = true ]; then
		record 6 "read the worker after a deploy that changes Go outside its directories" "BootEpoch unchanged ($SBASE_EPOCH), the same image, healthy" "$(status_line)" true
	else
		record 6 "read the worker after a deploy that changes Go outside its directories" "BootEpoch unchanged ($SBASE_EPOCH), the same image, healthy" "$(status_line)" false
	fi
	if plan=$(deploy_plan_clear); then
		record 6 "read the refresh plan" "no Node A computer in the plan, none in flight (home-only entries are information)" "$plan" true
	else
		record 6 "read the refresh plan" "no Node A computer in the plan, none in flight (home-only entries are information)" "${plan:-unreadable}" false
	fi
	assert_computers_same 6 "after the deploy"
}

step_7() {
	local log held ks
	load_service_base 7
	[ -n "$SINCE" ] || record 7 "needs --since" "the time before the lead removed the file" "not given" false
	check_key 7
	ks=$?
	if [ "$ks" = 2 ]; then
		# the wait look
		STATUS=$(read_service_status)
		log=$(supervisor_log "$SINCE") || log=""
		held=$(held_row 2>/dev/null) || held=unreadable
		rec 7 "read the worker with the key file absent" "not running (not unknown), BootEpoch unmoved ($SBASE_EPOCH): no restart counted" "$(status_line)" "$([ "$(jqs "$STATUS" '.running')" = false ] && [ "$(jqs "$STATUS" '.unknown // false')" = false ] && [ "$(jqs "$STATUS" '.boot_epoch')" = "$SBASE_EPOCH" ] && echo true || echo false)"
		rec 7 "read home's supervisor log" "a SERVICE-SECRET-WAIT line" "$(printf '%s\n' "$log" | grep -c 'SERVICE-SECRET-WAIT') line(s)" "$(printf '%s\n' "$log" | grep -q 'SERVICE-SECRET-WAIT' && echo true || echo false)"
		rec 7 "read home's supervisor log and the service_state row" "no SERVICE-HELD line, the row free (not held)" "row=$held; held lines $(printf '%s\n' "$log" | grep -c 'SERVICE-HELD')" "$([ "$held" = free ] && ! printf '%s\n' "$log" | grep -q 'SERVICE-HELD' && echo true || echo false)"
		printf '%s\n' "$SBASE_EPOCH" >"$OUT/s7.stamp"
		out "NOTE: put the key file back, then run --steps 7 again for the start look."
	else
		[ "$ks" = 0 ] || return
		[ -f "$OUT/s7.stamp" ] || record 7 "the start look" "the wait look recorded first" "no s7.stamp: run step 7 with the file absent first" false
		if poll_status ".running == true and (.unknown // false) == false and .healthy == true and .boot_epoch > $(cat "$OUT/s7.stamp")"; then
			record 7 "read the worker after the file came back" "started: healthy, BootEpoch above $(cat "$OUT/s7.stamp")" "$(status_line)" true
		else
			record 7 "read the worker after the file came back" "started: healthy, BootEpoch above $(cat "$OUT/s7.stamp")" "$(status_line)" false
		fi
		held=$(held_row 2>/dev/null) || held=unreadable
		rec 7 "read the service_state row" "free (not held)" "$held" "$([ "$held" = free ] && echo true || echo false)"
		printf '%s\n' "$STATUS" >"$OUT/base.service"
	fi
	assert_computers_same 7 "after the key was removed and put back"
}

step_8() {
	local code snapj base_inode now_inode
	load_service_base 8
	check_key 8 || true
	[ -f "$OUT/base.key" ] || record 8 "compared the key file with step 0's" "step 0's look" "no base.key" false
	base_inode=$(awk '{print $8" "$7}' "$OUT/base.key")
	now_inode=$(printf '%s' "$KEYSTATE" | awk '{print $8" "$7}')
	rec 8 "compared the key file with step 0's (change time and inode only)" "a different file (the new key)" "was ${base_inode:-?}, now ${now_inode:-unreadable}" "$([ -n "$now_inode" ] && [ "$now_inode" != "$base_inode" ] && echo true || echo false)"
	STATUS=$(read_service_status)
	rec 8 "read the worker after the restart on the new key" "running, healthy, BootEpoch above the last baseline ($SBASE_EPOCH)" "$(status_line)" "$([ "$(jqs "$STATUS" '.running')" = true ] && [ "$(jqs "$STATUS" '.healthy')" = true ] && [ "$(jqs "$STATUS" '.unknown // false')" = false ] && [ "$(jqs "$STATUS" '.boot_epoch')" -gt "$SBASE_EPOCH" ] && echo true || echo false)"
	snapj=$(episodes_snapshot) || snapj=""
	[ -n "$snapj" ] || record 8 "read the platform's list" "a decoded list" "unreadable" false
	pending_ids "$snapj" >"$OUT/base.pending.8"
	now_s >"$OUT/base.pending.8.time"
	if await_transcript 8 "$OUT/base.pending.8"; then
		measure_transcript 8
	else
		record 8 "waited for a transcript on the new key" "an episode transcribed within the bound" "none seen" false
	fi
	if [ -z "$OLD_KEY_FILE" ] || [ ! -r "$OLD_KEY_FILE" ] || [ -z "${CHOIR_HOST:-}" ]; then
		record 8 "called the platform with the revoked key" "--old-key-file (readable) and CHOIR_HOST named" "not named" false
	fi
	code=$(printf 'header = "Authorization: Bearer %s"\n' "$(cat "$OLD_KEY_FILE")" | curl -K - -s -o /dev/null --max-time 20 -w '%{http_code}' "$CHOIR_HOST/api/platform/operator/podcasts/episodes?need=transcript&limit=1" 2>/dev/null) || code=""
	rec 8 "called the operator episodes route with the revoked key" "HTTP 401 or 403 (a decoded refusal; 000, 200 and 5xx are not)" "${code:-no answer}" "$(case "$code" in 401 | 403) echo true ;; *) echo false ;; esac)"
	printf '%s\n' "$STATUS" >"$OUT/base.service"
	assert_computers_same 8 "after the rotation"
}

step_9() {
	assert_computers_same 9 "at the end"
}

observe() {
	local snap n rules rn us c snapj
	guard_worker_only "$SVC_ID" || finish 3
	snap=$(computers_snapshot) || snap=""
	n=$(printf '%s\n' "$snap" | grep -c .)
	record observe.computers "read each computer's boot epoch and running release" "$(expect_computers) computers" "count $n$([ -z "$snap" ] && echo ' (unreadable)'): $(printf '%s\n' "$snap" | tr '\n' ';')" "$([ -n "$snap" ] && [ "$n" = "$(expect_computers)" ] && echo true || echo false)"
	STATUS=$(read_service_status)
	if [ "$(jqs "$STATUS" '.unknown // false')" != false ]; then
		record observe.service "read the worker's status" "an answer (running or stopped, not unknown)" "UNKNOWN: $(jqs "$STATUS" '.why // "the process table or health could not be read"'); not read as stopped" false
	fi
	record observe.service "read the worker's status" "an answer" "$(status_line)" true
	rules=$(tap_rules) || rules=""
	rn=$(printf '%s\n' "$rules" | grep -c .)
	record observe.rules "read the worker tap's firewall rules (four tables)" "rules naming the tap, all four tables answering" "$rn rules$([ "$rn" = 0 ] && echo ' (or a table did not answer)')" "$([ "$rn" -gt 0 ] && echo true || echo false)"
	if check_key observe.key; then :; elif [ "$?" = 2 ]; then record observe.key "looked at the key file on Node A" "an answer" "absent" skip; fi
	us=$(nodeb_units_state) || us=""
	record observe.nodeb "read Node B's host unit(s)" "an answer" "${us:-unreadable}" "$([ -n "$us" ] && echo true || echo false)"
	snapj=$(episodes_snapshot) || snapj=""
	c=$(jqs "$snapj" '[.episodes[] | select(.has_transcript == false)] | length')
	record observe.episodes "read the platform's list of episodes" "a decoded list" "$c pending of $(jqs "$snapj" '.episodes | length')" "$([ -n "$snapj" ] && echo true || echo false)"
	step_preconditions observe.declaration
}

# ------------------------------------------------------------- selftest

selftest() {
	local fx=$ROOT/scripts/fixtures/service-worker-proof tmp rc fails=0 name want_tap
	[ -d "$fx" ] || { echo "no fixtures at $fx" >&2; exit 2; }
	tmp=$(mktemp -d "${TMPDIR:-/tmp}/service-worker-proof.XXXXXX") || exit 2
	trap 'rm -rf "$tmp"' EXIT
	chmod +x "$fx"/bin/*
	export PROOF_NODE_A=fixture-node-a PROOF_HOME=fixture-home CHOIR_HOST=https://fixture.invalid
	export PROOF_POLL_MAX=6 PROOF_POLL_SLEEP=0 PROOF_EPISODE_POLL_MAX=6 PROOF_EPISODE_POLL_SLEEP=0 PROOF_EXPECT_COMPUTERS=6 PROOF_CLOCK_CMD="$fx/bin/clock"
	export PROOF_REACH_ALLOW_TCP=198.51.100.7:443,198.51.100.7:80,203.0.113.50:443
	export PROOF_REACH_DENY_TCP=198.51.100.7:22,192.0.2.10:443,10.77.0.3:8080,192.168.1.1:80,2001:db8::9:443
	export PROOF_REACH_HOST_PORTS=8083,8085
	export PROOF_HOME_SQL=fixture-sql PROOF_SERVICE_GUEST_URL=http://10.77.0.2:8085
	export PATH="$fx/bin:$PATH" PROOF_DIGEST_CMD="$fx/bin/digest"

	# run_case NAME WANT_EXIT ARGS...: the case's world is set up here (CASE_PRE and
	# CASE_SETUP run in the world directory $w), then the script runs in the
	# background with its own SVW_WORLD, at most JOBS at a time. wait_case reports
	# its verdict; expect_out and expect_no wait for the case first. Cases share
	# nothing but the read-only fixtures, so the verdicts are those of serial runs.
	JOBS=${SELFTEST_JOBS:-8}
	PIDS=""
	run_case() {
		local cname=$1 want=$2 w="$tmp/$1" rules
		shift 2
		while [ "$(printf '%s' "$PIDS" | wc -w | tr -d ' ')" -ge "$JOBS" ]; do
			wait_oldest
		done
		mkdir -p "$w/out"
		cp "$fx"/world/* "$w/"
		rules=${CASE_RULES-$w/expect_rules.txt}
		[ -n "${CASE_PRE:-}" ] && eval "$CASE_PRE"
		[ -n "${CASE_SETUP:-}" ] && eval "$CASE_SETUP"
		echo "$want" >"$w/want"
		( export SVW_WORLD=$w PROOF_EXPECT_RULES=$rules; bash "$SELF" "$@" --out "$w/out" >"$w/stdout" 2>&1; echo $? >"$w/rc" ) &
		echo $! >"$w/pid"
		PIDS="$PIDS $!"
	}
	wait_oldest() {
		local first=${PIDS# }
		first=${first%% *}
		wait "$first" 2>/dev/null
		PIDS=${PIDS# }
		PIDS=${PIDS#"$first"}
	}
	wait_case() { # NAME: wait for the case and report it once
		local w="$tmp/$1" rc want
		[ -e "$w/reported" ] && return 0
		wait "$(cat "$w/pid")" 2>/dev/null
		rc=$(cat "$w/rc" 2>/dev/null || echo none); want=$(cat "$w/want")
		: >"$w/reported"
		if [ "$rc" = "$want" ]; then echo "ok   $1 (exit $rc)"; else echo "FAIL $1: exit $rc, wanted $want"; tail -8 "$w/stdout"; fails=$((fails + 1)); fi
	}
	wait_all() { local d; for d in "$tmp"/*/; do [ -f "$d/pid" ] && wait_case "$(basename "$d")"; done; }
	# expectations are queued and checked after every case has been launched
	EXPECTS=()
	expect_out() { EXPECTS+=("out|$1|$2"); }
	expect_no() { EXPECTS+=("no|$1|$2"); }
	check_expects() {
		local e kind name pat
		for e in ${EXPECTS[@]+"${EXPECTS[@]}"}; do
			kind=${e%%|*}; e=${e#*|}; name=${e%%|*}; pat=${e#*|}
			wait_case "$name"
			if [ "$kind" = out ]; then
				if grep -q -- "$pat" "$tmp/$name/stdout"; then echo "ok   $name output has: $pat"; else echo "FAIL $name output lacks: $pat"; tail -6 "$tmp/$name/stdout"; fails=$((fails + 1)); fi
			else
				if grep -q -- "$pat" "$tmp/$name/stdout" "$tmp/$name/out/result.jsonl" 2>/dev/null; then echo "FAIL $name output has: $pat"; fails=$((fails + 1)); else echo "ok   $name output has no: $pat"; fi
			fi
		done
	}
	FULL="--full --mac-worker-stopped --old-key-file $tmp/oldkey"
	printf 'old-key-value-that-must-never-print\n' >"$tmp/oldkey"
	ALL="0,1,2,3,4,5,9"

	# the happy paths: observe, and the steps the script completes alone
	CASE_SETUP="" run_case observe 0 --observe
	CASE_SETUP="" run_case allpass 0 $FULL --steps $ALL
	expect_out allpass "RESULT: PASS"
	expect_out allpass "engine parakeet, audio 590"
	expect_out allpass "VM process peak 1800 MiB"

	# F1: a missing or unreadable answer is a FAIL, never a verdict
	CASE_SETUP="touch \$w/knob.record_missing"; run_case f1-record-missing 1 --observe
	expect_out f1-record-missing "unreadable"
	# 4d4. the refresh-plan precondition is scoped to Node A (the paper is a standing candidate on
	# home): a home-only entry passes and is printed; an entry of Node A's, in any of the plan's three
	# lists, or a walk with a Node A member, or a Node A computer in motion, or a plan that cannot be
	# read, fails
	A1=computer-00000000000000000000000000000001
	HOMEC='{"vm_id":"vm-paper","computer_id":"computer-paper","warmness_class":"critical_protected"}'
	CASE_SETUP="printf '%s' '{\"candidates\":[$HOMEC],\"skipped\":[],\"pending\":[{\"vm_id\":\"vm-paper\",\"computer_id\":\"computer-paper\"}],\"ring_waiting\":[$HOMEC],\"ring_walk\":{\"id\":\"w\",\"status\":\"walking\"}}' >\$w/deploy_plan.json"
	run_case plan-home-only 0 $FULL --steps 0
	expect_out plan-home-only "candidates 1 (node a 0)"
	expect_out plan-home-only "ring_walk walking"
	CASE_SETUP="printf '%s' '{\"candidates\":[{\"vm_id\":\"$A1\"}],\"skipped\":[]}' >\$w/deploy_plan.json"
	run_case plan-node-a-candidate 1 $FULL --steps 0
	expect_out plan-node-a-candidate "candidates 1 (node a 1)"
	CASE_SETUP="printf '%s' '{\"candidates\":[$HOMEC],\"skipped\":[],\"pending\":[{\"computer_id\":\"$A1\"}]}' >\$w/deploy_plan.json"
	run_case plan-node-a-pending 1 $FULL --steps 0
	expect_out plan-node-a-pending "pending 1 (node a 1)"
	CASE_SETUP="printf '%s' '{\"candidates\":[],\"skipped\":[],\"ring_waiting\":[{\"vm_id\":\"$A1\"}],\"ring_walk\":{\"id\":\"w\",\"status\":\"walking\"}}' >\$w/deploy_plan.json"
	run_case plan-node-a-walking 1 $FULL --steps 0
	expect_out plan-node-a-walking "ring_waiting 1 (node a 1)"
	# an entry that names neither a vm nor a computer cannot be placed: it blocks
	CASE_SETUP="printf '%s' '{\"candidates\":[{}],\"skipped\":[]}' >\$w/deploy_plan.json"
	run_case plan-unplaceable 1 $FULL --steps 0
	CASE_SETUP="jq '.vms[\"$A1\"].phase=\"starting\"' \$w/host_state.json >\$w/hs.tmp && mv \$w/hs.tmp \$w/host_state.json"
	run_case plan-transitional-phase 1 $FULL --steps 0
	expect_out plan-transitional-phase "transitional phase"
	# the paper on home shares its vm id with Node A's stale stopped copy: an entry matching only a
	# stopped record (stopped at the baseline and now) is information, one matching a running record fails
	CASE_SETUP="jq '.vms[\"$A1\"].phase=\"stopped\"' \$w/host_state.json >\$w/hs.tmp && mv \$w/hs.tmp \$w/host_state.json; printf '%s' '{\"candidates\":[{\"vm_id\":\"$A1\",\"computer_id\":\"computer-paper\"}],\"skipped\":[],\"ring_walk\":{\"id\":\"w\",\"status\":\"walking\"}}' >\$w/deploy_plan.json"
	run_case plan-matches-only-stopped-record 0 $FULL --steps 0
	expect_out plan-matches-only-stopped-record "match only a stopped node a record"
	CASE_SETUP="printf '%s' '{\"candidates\":[{\"vm_id\":\"computer-00000000000000000000000000000002\",\"computer_id\":\"computer-paper\"}],\"skipped\":[]}' >\$w/deploy_plan.json"
	run_case plan-matches-running-record 1 $FULL --steps 0
	expect_out plan-matches-running-record "candidates 1 (node a 1)"
	# both phases are valid, but the phase moved after the step 0 baseline: running to stopped and
	# stopped to running each fail (a refresh in place stops a computer and boots it again)
	CASE_SETUP="printf stopped >\$w/knob.phase_flips_at_plan"
	run_case plan-phase-running-to-stopped 1 $FULL --steps 0
	expect_out plan-phase-running-to-stopped "off their step 0 phase"
	CASE_SETUP="jq '.vms[\"$A1\"].phase=\"stopped\"' \$w/host_state.json >\$w/hs.tmp && mv \$w/hs.tmp \$w/host_state.json; printf running >\$w/knob.phase_flips_at_plan"
	run_case plan-phase-stopped-to-running 1 $FULL --steps 0
	expect_out plan-phase-stopped-to-running "off their step 0 phase"
	CASE_SETUP="jq '.vms[\"$A1\"].phase=\"stopped\"' \$w/host_state.json >\$w/hs.tmp && mv \$w/hs.tmp \$w/host_state.json"
	run_case plan-stable-stopped 0 $FULL --steps 0
	expect_out plan-stable-stopped "1 node a records stably stopped"
	CASE_SETUP="printf 'not json' >\$w/deploy_plan.json"
	run_case plan-unreadable 1 $FULL --steps 0
	expect_out plan-unreadable "unreadable"
	CASE_SETUP="printf '%s' '{\"skipped\":[]}' >\$w/deploy_plan.json"
	run_case plan-no-candidates-key 1 $FULL --steps 0
	CASE_SETUP="printf '%s' '{\"candidates\":[],\"pending\":\"x\"}' >\$w/deploy_plan.json"
	run_case plan-pending-not-array 1 $FULL --steps 0

	# a later run finds the worker past its first start (BootEpoch 6): step 1 passes without
	# --first-deploy, writes the baseline step 2 loads, and fails with it
	CASE_SETUP="jq '.vms[\"service-podcast-worker\"].boot_epoch=6' \$w/host_state.json >\$w/hs.tmp && mv \$w/hs.tmp \$w/host_state.json"
	run_case later-run-epoch6 0 $FULL --steps 0,1,2
	expect_out later-run-epoch6 "step 1 mode: later-run"
	expect_no later-run-epoch6 "missing: run step 1 first"
	run_case first-deploy-epoch6 1 $FULL --steps 0,1,2 --first-deploy
	expect_out first-deploy-epoch6 "step 1 mode: first-deploy"
	CASE_SETUP="" run_case first-deploy-epoch1 0 $FULL --steps 0,1,2 --first-deploy

	CASE_SETUP="touch \$w/knob.key_unreadable"; run_case f1-key-unreadable 1 $FULL --steps 0
	expect_out f1-key-unreadable "an error is not absence"
	CASE_SETUP="touch \$w/knob.key_absent"; run_case f1-key-absent-step0 1 $FULL --steps 0
	expect_out f1-key-absent-step0 "absent"
	CASE_SETUP="touch \$w/knob.nodeb_unreadable"; run_case f1-nodeb-unreadable 1 $FULL --steps 0
	expect_out f1-nodeb-unreadable "unreadable: "
	CASE_SETUP="touch \$w/knob.episodes_unreadable"; run_case f1-episodes-unreadable 1 $FULL --steps 0
	CASE_SETUP="touch \$w/knob.status_unknown"; run_case f1-status-unknown 1 --observe
	expect_out f1-status-unknown "UNKNOWN"
	CASE_SETUP="touch \$w/knob.rules_unreadable"; run_case f1-rules-unreadable 1 --observe
	expect_out f1-rules-unreadable "did not answer"
	CASE_SETUP="touch \$w/knob.transcript_empty"; run_case f1-transcript-empty 1 $FULL --steps $ALL
	CASE_SETUP="touch \$w/knob.mem_unreadable"; run_case f1-mem-unreadable 1 $FULL --steps $ALL
	expect_out f1-mem-unreadable "peak 'unreadable'"

	# F2: reach, answers by name
	CASE_SETUP="touch \$w/knob.reach_open"; run_case f2-reach-open 1 $FULL --steps $ALL
	expect_out f2-reach-open "deny:<ip>:8080"
	CASE_SETUP="touch \$w/knob.reach_omit"; run_case f2-reach-omit 1 $FULL --steps $ALL
	expect_out f2-reach-omit "deny:<ip>:443"
	CASE_SETUP="touch \$w/knob.reach_no_answer"; run_case f2-reach-no-answer 1 $FULL --steps $ALL
	expect_out f2-reach-no-answer "no answer or not JSON"
	PROOF_REACH_DENY_TCP=198.51.100.7:22 CASE_SETUP="" run_case f2-too-few-targets 1 $FULL --steps $ALL
	expect_out f2-too-few-targets "denied 1"
	# an allowed target answered false is a fail too (an allowed route closed)
	CASE_SETUP="jq -c '.tcp[\"198.51.100.7:80\"]=false' \$w/reach_truth.json >\$w/t.tmp && mv \$w/t.tmp \$w/reach_truth.json"; run_case f2-allowed-closed 1 $FULL --steps $ALL
	expect_out f2-allowed-closed "allow:<ip>:80"

	# F3: the guard
	if bash "$SELF" --guard-check service:probe >/dev/null 2>&1; then echo "FAIL guard accepted the probe"; fails=$((fails + 1)); else echo "ok   guard refuses service:probe"; fi
	if bash "$SELF" --guard-check service:podcast-worker >/dev/null 2>&1 && bash "$SELF" --guard-check service-podcast-worker >/dev/null 2>&1; then echo "ok   guard accepts the worker"; else echo "FAIL guard refused the worker"; fails=$((fails + 1)); fi

	# F4: a computer moved during the controller restart: fail, and stop before step 5
	CASE_SETUP="touch \$w/knob.computer_epoch_moves_on_ctl_restart"; run_case f4-epoch-moved 1 $FULL --steps $ALL
	expect_no f4-epoch-moved "STEP 5"

	# F5: step 3 needs a pending episode that gets a transcript
	CASE_SETUP="touch \$w/knob.never_transcribes"; run_case f5-never-transcribes 1 $FULL --steps $ALL
	expect_out f5-never-transcribes "none seen"
	CASE_SETUP="touch \$w/knob.no_pending"; run_case f5-no-pending 1 $FULL --steps 0
	expect_out f5-no-pending "at least one"

	# F6: the key file's modes
	CASE_SETUP="touch \$w/knob.key_group_readable"; run_case f6-key-group-readable 1 $FULL --steps 0
	expect_out f6-key-group-readable "0400"

	# F7: Node B's unit running
	CASE_SETUP="touch \$w/knob.nodeb_active"; run_case f7-nodeb-running 1 $FULL --steps 0
	expect_out f7-nodeb-running "running: "

	# F8: the rules differ from the compiled set, no set named, the rules change over a controller restart
	CASE_SETUP="echo 'v4filter -A FORWARD -i vm-0xrl75vfdvk3 -j ACCEPT' >>\$w/expect_rules.txt"; run_case f8-rules-differ 1 $FULL --steps $ALL
	expect_out f8-rules-differ "equal to the compiled set"
	CASE_SETUP="" CASE_RULES="" run_case f8-no-expected-set 1 $FULL --steps $ALL; unset CASE_RULES
	CASE_SETUP="touch \$w/knob.rules_differ_after_ctl_restart"; run_case f8-rules-change-on-restart 1 $FULL --steps $ALL
	expect_out f8-rules-change-on-restart "equal to step 2's dump"

	# F9: the data image replaced by the kill
	CASE_SETUP="touch \$w/knob.data_img_changes"; run_case f9-data-image-changed 1 $FULL --steps $ALL
	expect_out f9-data-image-changed "the same file"

	# F12: the Mac worker attestation
	CASE_SETUP="" run_case f12-no-attestation 1 --full --old-key-file "$tmp/oldkey" --steps 0
	expect_out f12-no-attestation "not attested"

	# steps 6 to 8 after the lead's acts. prebase makes the baselines steps 0 and 1 would have made.
	prebase='jq -r ".vms|to_entries[]|select((.value.kind//\"computer\")!=\"service\")|\"\(.key) \(.value.boot_epoch//0) \(.value.guest_release//\"-\") \(.value.phase//\"-\")\"" $w/host_state.json | LC_ALL=C sort >$w/out/base.computers; echo "{\"boot_epoch\":1,\"running_image\":\"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\",\"pid\":4242}" >$w/out/base.service; echo "PRESENT root 700 root 400 44 1765000000 77" >$w/out/base.key'
	SINCE_ARG='--since "2026-12-08 07:00:00 UTC"'
	CASE_PRE=$prebase CASE_SETUP="" run_case step6 0 --full --steps 6
	CASE_PRE=$prebase CASE_SETUP="touch \$w/knob.service_down" run_case f6-down-after-deploy 1 --full --steps 6
	# F11: the secret wait look (file absent, not running, wait line, not held), then the start look
	CASE_PRE=$prebase CASE_SETUP="touch \$w/knob.key_absent; touch \$w/knob.service_down; touch \$w/knob.secret_wait" run_case f11-wait-look 0 --full --steps 7 --since "2026-12-08 07:00:00 UTC"
	CASE_PRE=$prebase CASE_SETUP="" run_case f11-start-without-wait-look 1 --full --steps 7 --since "2026-12-08 07:00:00 UTC"
	expect_out f11-start-without-wait-look "wait look recorded first"
	CASE_PRE="$prebase; echo 1 >\$w/out/s7.stamp" CASE_SETUP="jq -c '.vms[\"service-podcast-worker\"].boot_epoch = 2' \$w/host_state.json >\$w/h.tmp && mv \$w/h.tmp \$w/host_state.json" run_case f11-start-look 0 --full --steps 7 --since "2026-12-08 07:00:00 UTC"
	CASE_PRE=$prebase CASE_SETUP="touch \$w/knob.key_absent; touch \$w/knob.service_down" run_case f11-no-wait-line 1 --full --steps 7 --since "2026-12-08 07:00:00 UTC"
	expect_out f11-no-wait-line "SERVICE-SECRET-WAIT"
	CASE_PRE=$prebase CASE_SETUP="touch \$w/knob.key_absent; touch \$w/knob.service_down; touch \$w/knob.secret_wait; touch \$w/knob.held" run_case f11-held 1 --full --steps 7 --since "2026-12-08 07:00:00 UTC"
	expect_out f11-held "free (not held)"
	CASE_PRE=$prebase CASE_SETUP="touch \$w/knob.key_absent; touch \$w/knob.secret_wait" run_case f11-running-while-absent 1 --full --steps 7 --since "2026-12-08 07:00:00 UTC"
	# F10: rotation: the key file changed, the worker restarted on it, a transcript posted, the old key refused (decoded 401)
	rotepoch="jq -c '.vms[\"service-podcast-worker\"].boot_epoch = 2' \$w/host_state.json >\$w/h.tmp && mv \$w/h.tmp \$w/host_state.json"
	rot="$rotepoch; touch \$w/knob.key_rotated"
	CASE_PRE=$prebase CASE_SETUP="$rot" run_case f10-rotation 0 --full --mac-worker-stopped --old-key-file "$tmp/oldkey" --steps 8,9
	expect_out f10-rotation "HTTP 401 or 403"
	expect_out f10-rotation "RESULT: PASS"
	CASE_PRE=$prebase CASE_SETUP="$rot; printf 200 >\$w/oldkey.code" run_case f10-old-key-accepted 1 --full --old-key-file "$tmp/oldkey" --steps 8
	CASE_PRE=$prebase CASE_SETUP="$rot; printf 000 >\$w/oldkey.code" run_case f10-old-key-no-answer 1 --full --old-key-file "$tmp/oldkey" --steps 8
	CASE_PRE=$prebase CASE_SETUP="touch \$w/knob.key_rotated" run_case f10-not-restarted 1 --full --old-key-file "$tmp/oldkey" --steps 8
	expect_out f10-not-restarted "BootEpoch above"
	CASE_PRE=$prebase CASE_SETUP="$rotepoch" run_case f10-key-unchanged 1 --full --old-key-file "$tmp/oldkey" --steps 8
	CASE_PRE="" 

	# the derived tap is the one tapNameForVMID gives (sha256, base32, lower, 11 characters)
	want_tap=$(printf '%s' "$SVC_VMID" | openssl dgst -sha256 -binary | python3 -c "import sys,base64;print('vm-0'+base64.b32encode(sys.stdin.buffer.read()).decode().rstrip('=').lower()[:11])")
	if [ "$DEFAULT_TAP" = "$want_tap" ]; then echo "ok   the default tap is $want_tap"; else echo "FAIL the default tap is $DEFAULT_TAP, derived $want_tap"; fails=$((fails + 1)); fi

	# F13: redaction, and the key never printed
	for name in observe allpass f2-reach-open f10-rotation; do
		wait_case "$name"
		if grep -E '203\.0\.113|198\.51\.100|2001:db8|10\.77\.|fixture-node-a|fixture-home|[0-9a-f]{16}|old-key-value' "$tmp/$name/stdout" "$tmp/$name/out/result.jsonl" 2>/dev/null | head -3 | grep -q .; then
			echo "FAIL $name leaked an address, an alias, a long id or the key"
			grep -E '203\.0\.113|198\.51\.100|2001:db8|10\.77\.|fixture-node-a|fixture-home|[0-9a-f]{16}|old-key-value' "$tmp/$name/stdout" "$tmp/$name/out/result.jsonl" | head -3
			fails=$((fails + 1))
		else
			echo "ok   $name: no address, alias, long id or key in output"
		fi
	done
	if printf 'x 203.0.113.9 y 2001:db8::9 z 0123456789abcdef0123 k %s\n' "$PROOF_NODE_A" | redact | grep -E '203|2001|0123456789|fixture-node-a'; then
		echo "FAIL redact unit"; fails=$((fails + 1))
	else echo "ok   redact unit"; fi
	wait_all
	check_expects
	wait_case allpass
	jq -e -s 'map(select(.step != null)) | length >= 25 and all(.[]; has("step") and has("expectation") and has("observed") and has("pass"))' "$tmp/allpass/out/result.jsonl" >/dev/null && echo "ok   allpass result file is JSON lines with the four keys" || { echo "FAIL allpass result file"; fails=$((fails + 1)); }
	if [ "$fails" = 0 ]; then echo "service-worker.sh selftest: all cases passed"; exit 0; fi
	echo "service-worker.sh selftest: $fails failed"
	exit 1
}

# ------------------------------------------------------------------- main

if [ "${1:-}" = "--guard-check" ]; then
	guard_worker_only "${2:-}"
	exit $?
fi

while [ $# -gt 0 ]; do
	case "$1" in
	--observe) MODE=observe ;;
	--full) MODE=full ;;
	--selftest) MODE=selftest ;;
	--out) OUT=${2:-}; shift ;;
	--steps) STEPS=${2:-}; shift ;;
	--since) SINCE=${2:-}; shift ;;
	--old-key-file) OLD_KEY_FILE=${2:-}; shift ;;
	--mac-worker-stopped) MAC_STOPPED=1 ;;
	--expect-commit) EXPECT_COMMIT=${2:-}; shift ;;
	--first-deploy) FIRST_DEPLOY=1 ;;
	-h | --help) usage ;;
	*) echo "unknown argument: $1" >&2; usage ;;
	esac
	shift
done

[ -n "$MODE" ] || usage
[ "$MODE" = selftest ] && selftest
[ -n "$OUT" ] || { echo "--out DIR is required" >&2; exit 2; }
command -v jq >/dev/null 2>&1 || { echo "needs jq on PATH" >&2; exit 2; }
[ -n "${PROOF_NODE_A:-}" ] && [ -n "${PROOF_HOME:-}" ] || { echo "PROOF_NODE_A and PROOF_HOME (ssh aliases) are required" >&2; exit 2; }
mkdir -p "$OUT" || exit 2

init_redact
out "service worker proof, mode $MODE, $(now)"
if [ "$MODE" = observe ]; then
	observe
	finish 0
fi

[ -n "$STEPS" ] || STEPS=0,1,2,3,4,5,9
list=$(printf '%s' "$STEPS" | tr ',' '\n' | LC_ALL=C sort -u)
for s in $list; do
	case "$s" in [0-9]) ;; *) echo "bad step: $s" >&2; exit 2 ;; esac
done
for s in $list; do
	if [ "$s" != 0 ] && [ ! -f "$OUT/base.computers" ]; then
		out "step $s needs step 0's baseline in --out (run step 0 first, in this directory)"
		finish 2
	fi
	"step_$s"
done
finish 0
