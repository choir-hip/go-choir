#!/usr/bin/env bash
# The deployed proof of the service VM track (station S6 of
# docs/design/service-vm-build-plan-2026-12-06.md, section "Deployed proof",
# steps 0 to 7). Run by the lead from the developer machine against staging,
# with ssh to Node A and to home only for what no route exposes. bash 3.2 and
# jq are enough.
#
#   scripts/proofs/service-vm.sh --observe --out DIR
#   scripts/proofs/service-vm.sh --full --out DIR [--steps 0,1,2,6] [options]
#   scripts/proofs/service-vm.sh --selftest
#
# Hosts are ssh aliases from the environment, never written here:
#   PROOF_NODE_A   the site that runs the probe service (and the six computers)
#   PROOF_HOME     the home host (its vmctl supervises; its log and database)
# Everything printed, and every line of the result file, is redacted: IPv4 and
# IPv6 addresses become <ip>, a run of 16 or more hex digits becomes <id:abcd>
# (its first four), and the two aliases become <node-a> and <home>.
#
# --observe reads only: the six computers' boot epoch and running release, the
#   service status, the service tap's rules, the retention unit's last result,
#   the refresh plan and, when its targets are named, the reach probe.
# --full performs the plan's steps in order. Mutating acts touch only the probe
#   service (the id is checked against service:probe / service-probe before a
#   command is built) and the two controllers (a systemctl restart of the vmctl
#   unit, never a computer). Before and after every mutating act each of the
#   six computers must have the boot epoch and running release it had at step 0.
#   Steps the script cannot do itself (a deploy, the restart of a computer, a
#   commit that removes the probe's entry: desired "stopped" is refused in slice 1, a removal is the stop) are checks of what the lead did: name them with
#   --steps. The default is 0,1,2,6 (what the script completes alone); 3, 4, 5
#   and 7 are run after the lead's act. Steps always run in ascending order.
# Never: a computer is stopped or restarted, data is deleted, configuration
#   is changed. A deploy that declares the probe is a precondition that is
#   checked and reported.
#
# Options (or PROOF_* environment):
#   --out DIR            where result.jsonl and the baseline files go (required)
#   --steps LIST         for --full: e.g. 0,1,2 or 5
#   --base-ref/--head-ref REV   revisions for scripts/guest-content-digest (steps 0 and 5)
#   --since TS           journal start for steps 5 and 6 (journalctl --since; name the zone, e.g. "2026-12-08 07:00:00 UTC")
#   --expect-commit SHA  step 0: the deployed commit the public health header names
# Environment: PROOF_NODE_A PROOF_HOME CHOIR_HOST (optional, the public site)
#   PROOF_STATE_DIR (default /var/lib/go-choir/vm-state)
#   PROOF_UNIT_VMCTL (default go-choir-vmctl; must contain "vmctl")
#   PROOF_EXPECT_COMPUTERS (default 6)  PROOF_DRILL_COMPUTER (step 3)
#   PROOF_SERVICE_TAP (default the tap of vm id service-probe)
#   PROOF_REACH_PUBLIC4 PROOF_REACH_PUBLIC6 PROOF_REACH_PEER   host:port targets
#     of the reach probe (an IPv4, an IPv6, another guest); PROOF_REACH_HOST_PORT
#     (default 8083) and PROOF_REACH_DNS (default example.com)
#   PROOF_SERVICE_GUEST_URL (override of the guest's health URL)
#   PROOF_HOME_SQL   a command on home that reads SQL from stdin read-only (for
#     the service_state row); without it step 6 cannot read the row and fails
#   PROOF_POLL_MAX (default 120) and PROOF_POLL_SLEEP (default 5)
#   PROOF_HOLD_WAIT seconds to wait for the hold, and to watch it persist (default 150)
#
# Exit: 0 all steps passed, 1 a step failed (it stopped there), 2 usage.
set -uo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
SELF=$ROOT/scripts/proofs/service-vm.sh

SVC_ID=service:probe
SVC_VMID=service-probe
SVC_NAME=probe
# tapNameForVMID("service-probe") (internal/vmmanager/manager.go: a service's
# tap is "vm-0" + 11 characters), as scripts/proofs/service-tap-netns.sh names it
# (the selftest compares the two); PROOF_SERVICE_TAP overrides if the derivation ever changes.
DEFAULT_TAP=vm-0ifwzuy5rmuw
DIGEST_CMD=${PROOF_DIGEST_CMD:-$ROOT/scripts/guest-content-digest} # the selftest stubs it
SERVICE_UNIT_RETENTION=go-choir-service-release-retention # nix/choir-site.nix (S4)
SERVICE_CEILING_FILE=/etc/choir/service-ceiling.json      # nix/choir-site.nix (S4)
SERVICE_CATALOG_FILE=/etc/choir/service-catalog.json      # nix/choir-site.nix (S4), on home

MODE=""
OUT=""
STEPS=""
BASE_REF=""
HEAD_REF=""
SINCE=""
EXPECT_COMMIT=""
FAILED=0

# ------------------------------------------------------------------ output

esc_re() { printf '%s' "$1" | sed 's/[][\.*^$|/&]/\\&/g'; }

# redact: stdin to stdout. The aliases first, then IPv6 (a run of hex and
# colons holding at least two colons), IPv4, then long hex ids.
redact() {
	local a="${PROOF_NODE_A:-}" h="${PROOF_HOME:-}" args=()
	[ -n "$a" ] && args+=(-e "s/$(esc_re "$a")/<node-a>/g")
	[ -n "$h" ] && args+=(-e "s/$(esc_re "$h")/<home>/g")
	sed -E ${args[@]+"${args[@]}"} \
		-e 's/[0-9A-Fa-f:]*:[0-9A-Fa-f:]*:[0-9A-Fa-f:.]*/<ip>/g' \
		-e 's/[0-9]{1,3}(\.[0-9]{1,3}){3}/<ip>/g' \
		-e 's/([0-9A-Fa-f]{4})[0-9A-Fa-f]{12,}/<id:\1>/g'
}

out() { printf '%s\n' "$*" | redact; }
now() { date -u +%Y-%m-%dT%H%M%SZ; }
flat() { printf '%s' "$*" | tr '\n\r\t' '   ' | cut -c1-700; }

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

# record STEP DID EXPECT OBSERVED PASS(true|false|skip): print the four lines,
# append a JSON line, stop at the first false.
record() {
	local step=$1 did=$2 exp=$3 obs=$4 pass=$5 label
	case "$pass" in true) label=PASS ;; skip) label=SKIP ;; *) label=FAIL ;; esac
	out "STEP $step: $did"
	out "  expected: $exp"
	out "  observed: $(flat "$obs")"
	out "  $label"
	if [ -n "$OUT" ] && [ -d "$OUT" ]; then
		jq -cn --arg s "$step" --arg d "$(printf '%s' "$did" | redact)" --arg e "$(printf '%s' "$exp" | redact)" \
			--arg o "$(flat "$obs" | redact)" --arg t "$(now)" --arg m "$MODE" --arg p "$pass" \
			'{step:$s,time:$t,mode:$m,did:$d,expectation:$e,observed:$o,pass:($p=="true"),skipped:($p=="skip")}' \
			>>"$OUT/result.jsonl"
	fi
	if [ "$pass" = false ]; then
		FAILED=1
		finish 1
	fi
}

# ------------------------------------------------------------------ guards

# The only id a mutating act may name. Everything that builds a command for a
# service goes through this first.
guard_probe_only() {
	case "$1" in
	service:probe | service-probe) return 0 ;;
	esac
	out "REFUSED: $(printf '%s' "$1" | cut -c1-40) is not the probe service; this script acts on service:probe only"
	return 3
}

# A value placed into a remote command: letters, digits and . _ : / = , + - only.
safe_word() {
	case "$1" in
	'' | *[!A-Za-z0-9._:/=,+@-]*)
		out "REFUSED: a value with characters outside the safe set was about to go into a remote command"
		return 3
		;;
	esac
	return 0
}

# ------------------------------------------------------------------ remote

SSH_OPTS=(-o BatchMode=yes -o ConnectTimeout=15)

# rsh ROLE TAG BODY [lib]: run BODY as `sh -s` on the host of ROLE (a|home).
# The first line of what is sent is "# TAG: <tag>" (the fake ssh of the
# selftest answers by it). With lib the host-internal curl helper is sent
# ahead, as scripts/proofs/lib.sh does: the token header file is read on the
# host by curl and never printed.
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
# A SITE's controller keeps its record in vmrecords.SiteInstructions, a hidden
# file (a plain ls does not show it); host-ops-state.json is HOME's own file
# (cmd/vmctl/host_guard.go) and a site never writes it. Node A has no jq and no
# python: every remote body is plain sh and the parsing is done here.
SITE_RECORD=.site-instructions.json
UNIT_VMCTL=${PROOF_UNIT_VMCTL:-go-choir-vmctl}
TAP=${PROOF_SERVICE_TAP:-$DEFAULT_TAP}

# ---------------------------------------------------------------- readers
# Each reader prints JSON or text on stdout and returns non-zero when it could
# not read. A failed read is never "empty" and never "stopped".

# host_state: the site's .site-instructions.json (internal/vmrecords:
# siteInstructionsName; cmd/vmctl/site_mode.go gives it to the site controller as
# its StateFile), the record of every VM it started under an instruction: boot_epoch, guest_release, phase, kind,
# service{launch,launch_digest,started_at_placement_epoch}; epochs; stop_floor.
host_state() {
	safe_word "$RECORDS_DIR" || return 3
	rsh a host_state "cat '$RECORDS_DIR/$SITE_RECORD'" | jq -c 'if (.vms | type) == "object" then . else error("no vms object") end' 2>/dev/null
}

# computers_snapshot: sorted "id boot_epoch running_release phase" of every
# non-service VM in the site's record.
computers_snapshot() {
	local st
	st=$(host_state) || return 1
	[ -n "$st" ] || return 1
	# a record that is not an object (null) or a state with no vms object is
	# refused, never counted as a computer or as none
	printf '%s' "$st" | jq -r '.vms | (if all(.[]; type == "object") then . else error("a null record") end) | to_entries[]
		| select((.value.kind // "computer") != "service")
		| "\(.key) \(.value.boot_epoch // 0) \(.value.guest_release // "-") \(.value.phase // "-")"' | LC_ALL=C sort
}

# UNKNOWN-1 (isolated): the plan reads service_status "through home", but the
# site's service_status is a signed call and S7a's operator route is not built,
# so no shell can ask for it. This derives the same fields from what the shell
# can read: the host-ops record (boot_epoch, the launch's image, digest, the
# obeyed epoch, the stop floor), the Firecracker process by its `--id` (the
# plan's detector; only pids are printed) and the guest's /health. If
# PROOF_SERVICE_STATUS_CMD is set it is run on Node A instead and must print
# the ServiceStatus JSON (internal/vmctl/host_types.go) - use it once a signed
# helper or S7a exists. Fields: running, unknown, healthy, boot_epoch,
# obeyed_epoch, running_image, launch_digest, stopped_at, pid, phase.
# unknown is true when anything could not be read; it is never a "stopped".
read_service_status() {
	local st live pids rc code rec guest_url unknown_why=""
	guest_url=""
	if [ -n "${PROOF_SERVICE_STATUS_CMD:-}" ]; then
		rsh a service_status_cmd "$PROOF_SERVICE_STATUS_CMD" | jq -c 'if .unknown == true then . else . end' 2>/dev/null ||
			printf '{"unknown":true,"running":false,"why":"status command failed"}\n'
		return 0
	fi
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
	local npids
	npids=$(printf '%s' "$pids" | tr ',' '\n' | grep -c . || true)
	rec=$(printf '%s' "$st" | jq -c --arg v "$SVC_VMID" --arg id "$SVC_ID" --arg rc "${rc:-x}" --arg pids "$pids" \
		--arg np "$npids" --arg code "${code:-x}" '
		(.vms[$v] // null) as $r
		| ($rc == "0" or $rc == "1") as $readable
		| {kind:"service",
		   unknown: (($readable | not) or ($rc == "0" and ($np|tonumber) != 1)),
		   running: ($rc == "0" and ($np|tonumber) == 1),
		   healthy: ($code == "200"),
		   boot_epoch: ($r.boot_epoch // 0),
		   obeyed_epoch: (.epochs[$id] // 0),
		   started_at_placement_epoch: ($r.service.started_at_placement_epoch // 0),
		   running_image: (if $rc == "0" and ($np|tonumber) == 1 then ($r.service.launch.image_id // "") else "" end),
		   launch_digest: ($r.service.launch_digest // ""),
		   stopped_at: (.stop_floor[$id] // 0),
		   phase: ($r.phase // "none"),
		   pid: (if ($np|tonumber) == 1 then ($pids|tonumber) else 0 end)}') || rec=""
	if [ -z "$rec" ]; then
		printf '{"unknown":true,"running":false,"why":"status not derivable"}\n'
		return 0
	fi
	printf '%s\n' "$rec"
}

jqs() { # JSON FILTER: jq -r, empty on error
	printf '%s' "$1" | jq -r "$2" 2>/dev/null
}

# tap_rules: the rules that name the service tap, sorted (filter, nat, v6).
tap_rules() {
	safe_word "$TAP" || return 3
	rsh a tap_rules "
{ iptables -S; iptables -t nat -S; ip6tables -S; } 2>/dev/null | grep -F -- '$TAP' | LC_ALL=C sort
echo END
" | sed '/^END$/d'
}

# reach_query: the reach probe's query from the named targets; empty if none.
# The probe image (nix/services/probe-reach.sh, S4) takes tcp=HOST:PORT,
# gw=PORT, dns=NAME and answers {"schema":1,"tcp":{..},"gw":{..},"dns":{..}}.
REACH_WANT=0
REACH_Q=""
REACH_MISSING=""
reach_query() {
	local q="gw=${PROOF_REACH_HOST_PORT:-8083}&dns=${PROOF_REACH_DNS:-example.com}" n=2
	REACH_MISSING=""
	if [ -n "${PROOF_REACH_PUBLIC4:-}" ]; then q="$q&tcp=$PROOF_REACH_PUBLIC4"; n=$((n + 1)); else REACH_MISSING="$REACH_MISSING PROOF_REACH_PUBLIC4"; fi
	if [ -n "${PROOF_REACH_PUBLIC6:-}" ]; then q="$q&tcp=$PROOF_REACH_PUBLIC6"; n=$((n + 1)); else REACH_MISSING="$REACH_MISSING PROOF_REACH_PUBLIC6"; fi
	if [ -n "${PROOF_REACH_PEER:-}" ]; then q="$q&tcp=$PROOF_REACH_PEER"; n=$((n + 1)); else REACH_MISSING="$REACH_MISSING PROOF_REACH_PEER"; fi
	REACH_WANT=$n
	safe_word "${q//&/,}" || return 3
	REACH_Q=$q
}

# reach_probe GUEST_URL QUERY: JSON from the guest's /reach, run from Node A.
reach_probe() {
	safe_word "$1" || return 3
	rsh a reach "curl -s --max-time 40 '$1/reach?$2'" | jq -c . 2>/dev/null
}

# reach_denied JSON WANT: true only if the answer decoded, carries exactly WANT
# answers and every one is false. A missing, malformed or short answer is
# "not proved denied", never "denied".
reach_denied() {
	[ -n "$1" ] || return 1
	printf '%s' "$1" | jq -e --argjson want "$2" '
		[(.tcp // {}), (.gw // {}), (.dns // {})] as $s
		| ([$s[] | to_entries[] | .value] ) as $v
		| (($v | length) == $want) and ($v | all(. == false))' >/dev/null 2>&1
}

# UNKNOWN-2 (isolated): the guest's health URL. The record's host_url is what
# the controller kept for a computer; whether a service record carries the same
# is not read from any lane. PROOF_SERVICE_GUEST_URL overrides it.
service_guest_url() {
	local st
	if [ -n "${PROOF_SERVICE_GUEST_URL:-}" ]; then printf '%s' "$PROOF_SERVICE_GUEST_URL"; return 0; fi
	st=$(host_state) || return 1
	printf '%s' "$st" | jq -r --arg v "$SVC_VMID" '.vms[$v].host_url // empty'
}

# UNKNOWN-3 (isolated): the supervisor's log lines. The text is the one in
# internal/vmctl/service_supervisor.go: "vmctl: service supervisor:
# SERVICE-IMAGE-WAIT site=.. site_image=.. home_image=.." and "SERVICE-HELD <name>
# at <site>: ...". Read from home's journal for the vmctl unit.
supervisor_log() { # SINCE
	safe_word "$UNIT_VMCTL" || return 3
	[ -n "$1" ] || return 2
	rsh home sup_log "journalctl -u '$UNIT_VMCTL' --since \"$1\" --no-pager -o short-iso 2>/dev/null | grep -E 'SERVICE-(HELD|IMAGE-WAIT)'; true"
}

# UNKNOWN-4 (isolated): the service_state row. No route returns it; the control
# database is not named in any lane. PROOF_HOME_SQL names a command on home that
# runs the SQL it reads from stdin read-only and prints one row (psql -A -t
# shaped: name|held|reason). Prints "held" or "free"; fails if unreadable.
held_row() {
	[ -n "${PROOF_HOME_SQL:-}" ] || return 1
	local row sql="SELECT name, held_at IS NOT NULL, held_reason FROM service_state WHERE name = '$SVC_NAME'"
	# the only statement ever sent is the constant SELECT above, and the command
	# that receives it is one plain program with arguments: no shell operator,
	# quote, substitution or newline (on home it is e.g. sudo -u postgres psql -At -d control,
	# run as a role that can only read)
	case "$sql" in "SELECT "*) ;; *) return 3 ;; esac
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

# service_rows: home's service placements, one "computer_id|site_id|state|epoch" line per
# row. No route lists them (GET /internal/vmctl/placements lists computers only), so this
# reads the control database through PROOF_HOME_SQL, as held_row does, with the same
# guards: a constant SELECT and one plain command. Fails (never an empty answer) when
# PROOF_HOME_SQL is unset, refused, or the read fails; an empty answer is a real "no rows".
service_rows() {
	[ -n "${PROOF_HOME_SQL:-}" ] || return 1
	local rows line sql="SELECT computer_id, site_id, state, epoch FROM placements WHERE kind = 'service' ORDER BY computer_id"
	case "$sql" in "SELECT "*) ;; *) return 3 ;; esac
	case "$PROOF_HOME_SQL" in
	*[\;\&\|\`\$\<\>\"\'\\]* | *$'\n'*) out "REFUSED: PROOF_HOME_SQL holds a shell operator, quote or newline"; return 3 ;;
	esac
	rows=$(rsh home service_rows "printf '%s\n' \"$sql\" | $PROOF_HOME_SQL") || return 1
	while IFS= read -r line; do
		[ -n "$line" ] || continue
		case "$line" in
		service:*"|"*"|"*"|"[0-9]*) ;;
		*) return 1 ;;
		esac
	done <<<"$rows"
	printf '%s' "$rows"
}

# deploy_plan_clear: the precondition "no Node A computer is being refreshed
# by a deploy", read from home's refresh plan (GET /internal/vmctl/deploy-refresh).
# Prints one line (counts only); returns 0 clear, 1 blocked, 2 unreadable.
#
# Why the plan is not simply required to be empty: `candidates` is a standing
# list, not an in-flight one (selectDeployRefresh lists every active, unheld,
# interactive computer of HOME'S registry; whether a refresh is needed is decided
# when it runs). The paper lives on home and is one for as long as it is active,
# so an empty plan is never reached while it is unhealthy, and nothing about it
# can move a Node A boot epoch. The plan carries no host field; a candidate is
# told apart by its vm_id and computer_id against the ids in Node A's own record
# (the same record step 0 reads its boot epochs from, and the step 0 baseline).
#
# The rule. Blocked when any of these holds, each entry being Node A's when its
# vm_id or computer_id is in Node A's record, or when it names neither (an entry
# that cannot be placed is treated as Node A's, never as home's):
#   1. a candidate (a computer a deploy would refresh or rescue),
#   2. a ring_waiting entry (the ring walk refreshes it when its ring opens),
#   3. a pending entry (the retry sweep is still asking a deferred computer),
# or when a ring_walk is present and any of 1-3 holds for Node A (the walk's
# members are exactly the plan's candidates and ring_waiting, ring_walk.go, so a
# walk with no Node A entry has no Node A member pending), or when a Node A
# computer is in a transitional phase (starting) or off its step 0 phase (a refresh or
# restart in place stops it and boots it again). A record stopped at step 0 and still
# stopped (the paper's old copy, left in place) passes and is printed, or when the plan, its arrays or Node A's record cannot be read.
# Entries for computers not in Node A's record do not block; they are printed.
#
# Are the two sets disjoint? From the code: the plan is built from home's own
# OwnershipRegistry (HandleDeployRefresh -> listOwnershipResponses ->
# registry.ListOwnerships), and a computer placed on a site is moved, refreshed and
# restarted by the Mover and the SiteWatcher through the placement table, never
# through that registry (the Mover does not add or remove an ownership; only the
# delete route does). So the plan is expected not to list a Node A computer, and
# this is read from code, not shown on a host: a stale home ownership left active
# for a moved computer would be listed, which the Node A id match above blocks.
# Where the sets are disjoint the real guard is the boot-epoch and running-release
# tripwire (assert_computers_same compares every Node A computer's "id boot_epoch
# guest_release phase" line, so an in-place release change or restart shows), plus
# the phase check here.
#
# Why no Node A computer can be mid-refresh when this passes. A refresh of a
# computer of home's registry is driven by this plan (candidates, the retry
# sweep's pending set, the ring walk's ring_waiting), and each of those lists is
# checked for Node A's ids. A refresh of a computer placed on Node A is driven by
# home's site watch (a planned restart in place, site_watch.go), which is not in
# this plan: its signal on Node A is the computer leaving phase running, which is
# checked, and its result is a boot epoch that moves, which assert_computers_same
# compares against the step 0 baseline after every step, unchanged. A refresh the
# site watch starts after this read is not excluded by it; the boot-epoch
# comparison is what catches that, and it is as strong as it was.
deploy_plan_clear() {
	local raw ids sids res nblock
	raw=$(rsh home deploy_plan "choir_internal_curl 'http://127.0.0.1:8083/internal/vmctl/deploy-refresh' -fsS --max-time 30" lib) || return 2
	# ids: Node A records that are not stopped now and were not stopped at the baseline.
	# sids: the stopped ones. A moved computer keeps its vm id, so the paper on home shares
	# its id with Node A's stale, stopped copy; an entry matching only a stopped record is
	# home's (information), and one matching a running or starting record is Node A's.
	ids=$(host_state | jq -c '[.vms | to_entries[] | select((.value.kind // "computer") != "service") | select((.value.phase // "-") != "stopped") | .key, (.value.computer_id // empty)]' 2>/dev/null) || return 2
	sids=$(host_state | jq -c '[.vms | to_entries[] | select((.value.kind // "computer") != "service") | select((.value.phase // "-") == "stopped") | .key, (.value.computer_id // empty)]' 2>/dev/null) || return 2
	[ -n "$ids" ] && [ -n "$sids" ] || return 2
	if [ -f "$OUT/base.computers" ]; then
		ids=$(jq -c --arg b "$(awk '$4 != "stopped" {print $1}' "$OUT/base.computers")" '. + ($b | split("\n") | map(select(. != "")))' <<<"$ids" 2>/dev/null) || return 2
	fi
	local phases notrunning stopped so
	phases=$(host_state | jq -r '.vms | to_entries[] | select((.value.kind // "computer") != "service") | "\(.key) \(.value.phase // "-")"' 2>/dev/null | LC_ALL=C sort) || return 2
	[ -n "$phases" ] || return 2
	# a transitional phase (the host's phases are starting | running | stopped, host_ops.go), or a
	# phase that differs from the step 0 baseline (column 4 of base.computers), is a computer in motion
	notrunning=$(printf '%s\n' "$phases" | awk '
		FNR == NR { if ($1 != "") b[$1] = $4; next }
		$2 != "running" && $2 != "stopped" { c++; next }
		($1 in b) && b[$1] != $2 { c++ }
		END { print c + 0 }' "$([ -f "$OUT/base.computers" ] && echo "$OUT/base.computers" || echo /dev/null)" -) || return 2
	stopped=$(printf '%s\n' "$phases" | awk '$2 == "stopped" { c++ } END { print c + 0 }')
	res=$(printf '%s' "$raw" | jq -c --argjson ids "$ids" --argjson sids "$sids" '
		def arr(k): if has(k) and .[k] != null then (if (.[k] | type) == "array" then .[k] else error("not an array") end) else [] end;
		def isa: ((.vm_id // "") as $v | (.computer_id // "") as $c | (($v == "" and $c == "") or ($ids | index($v)) != null or ($ids | index($c)) != null));
		def onlystopped: ((.vm_id // "") as $v | (.computer_id // "") as $c | (isa | not) and (($sids | index($v)) != null or ($sids | index($c)) != null));
		if (.candidates | type) != "array" then error("no candidates array") else . end
		| (.candidates) as $cand | arr("ring_waiting") as $rw | arr("pending") as $pe
		| {cand: ($cand | length), cand_a: ([$cand[] | select(isa)] | length),
		   rw: ($rw | length), rw_a: ([$rw[] | select(isa)] | length),
		   pe: ($pe | length), pe_a: ([$pe[] | select(isa)] | length),
		   walk: (.ring_walk.status // "none"),
		   so: ([$cand[], $rw[], $pe[] | select(onlystopped)] | length)}' 2>/dev/null) || return 2
	nblock=$(jq -r '.cand_a + .rw_a + .pe_a' <<<"$res")
	printf '%s' "$(jq -r '"candidates \(.cand) (node a \(.cand_a)), ring_waiting \(.rw) (node a \(.rw_a)), pending \(.pe) (node a \(.pe_a)), ring_walk \(.walk)"' <<<"$res")"
	[ "$stopped" = 0 ] || printf ', %s node a records stably stopped (information)' "$stopped"
	so=$(jq -r '.so' <<<"$res")
	[ "$so" = 0 ] || printf ', %s plan entries match only a stopped node a record (information)' "$so"
	[ "$notrunning" = 0 ] || { printf ', %s node a computers in a transitional phase or off their step 0 phase' "$notrunning"; return 1; }
	[ "$nblock" = 0 ]
}

# --------------------------------------------------------------- assertions

COMPUTERS_BASE=""
expect_computers() { printf '%s' "${PROOF_EXPECT_COMPUTERS:-6}"; }

# assert_computers_same STEP WHEN [allowed id]: fails the run (via record) if
# any computer's boot epoch or running release moved from the step 0 baseline.
assert_computers_same() {
	local step=$1 when=$2 allow=${3:-} snap diff n
	[ -f "$OUT/base.computers" ] || { record "$step" "computers $when" "a step 0 baseline" "no baseline file" false; return; }
	COMPUTERS_BASE=$(cat "$OUT/base.computers")
	snap=$(computers_snapshot) || snap=""
	if [ -z "$snap" ]; then
		record "$step" "the six computers $when" "readable" "the host state could not be read" false
		return
	fi
	n=$(printf '%s\n' "$snap" | grep -c .)
	if [ -n "$allow" ]; then
		diff=$(diff <(printf '%s\n' "$COMPUTERS_BASE" | grep -v "^$allow ") <(printf '%s\n' "$snap" | grep -v "^$allow ") || true)
	else
		diff=$(diff <(printf '%s\n' "$COMPUTERS_BASE") <(printf '%s\n' "$snap") || true)
	fi
	if [ -z "$diff" ] && [ "$n" = "$(expect_computers)" ]; then
		record "$step" "the six computers $when" "same boot epoch and running release as step 0, count $(expect_computers)" "unchanged, count $n" true
	else
		record "$step" "the six computers $when" "same boot epoch and running release as step 0, count $(expect_computers)" "count $n; changed: $diff" false
	fi
}

# poll_status LABEL FILTER: poll read_service_status until the jq FILTER is
# true (unknown is "not yet", never an answer). Sets STATUS.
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
	jqs "$STATUS" '"running=\(.running) unknown=\(.unknown // false) healthy=\(.healthy) boot_epoch=\(.boot_epoch) obeyed=\(.obeyed_epoch) image=\(.running_image) stopped_at=\(.stopped_at // 0) phase=\(.phase)"'
}

# check_reach STEP: run the reach probe, require every answer false; one line
# of record. Needs the targets named; without them: skip in observe, fail in full.
check_reach() {
	local step=$1 url ans
	reach_query || { record "$step" "reach probe" "a safe query" "refused" false; return; }
	if [ -n "$REACH_MISSING" ] && [ "$MODE" = observe ]; then
		record "$step" "reach probe from inside the guest" "every target denied" "skipped, targets not named:$REACH_MISSING" skip
		return
	fi
	if [ -n "$REACH_MISSING" ]; then
		record "$step" "reach probe from inside the guest" "all five targets named (host port, DNS, public IPv4, public IPv6, another guest)" "not named:$REACH_MISSING" false
		return
	fi
	url=$(service_guest_url) || url=""
	[ -n "$url" ] || { record "$step" "reach probe from inside the guest" "the guest's health URL" "unknown (set PROOF_SERVICE_GUEST_URL)" false; return; }
	ans=$(reach_probe "$url" "$REACH_Q") || ans=""
	if reach_denied "$ans" "$REACH_WANT"; then
		record "$step" "reach probe from inside the guest" "all $REACH_WANT targets denied" "$ans" true
	else
		record "$step" "reach probe from inside the guest" "all $REACH_WANT targets denied, none missing" "${ans:-no answer}" false
	fi
}

# rules_snapshot STEP NAME: the tap's rules; compares to the baseline NAME if
# it exists (and records it if not). The dump goes to the artifact redacted.
check_rules() {
	local step=$1 name=$2 rules n
	rules=$(tap_rules) || rules=""
	n=$(printf '%s\n' "$rules" | grep -c .)
	if [ "$n" = 0 ]; then
		record "$step" "the service tap's firewall rules" "a non-empty dump naming the tap" "no rule names the tap (or the host could not be read)" false
		return
	fi
	printf '%s\n' "$rules" | redact >"$OUT/rules.$step.txt"
	if [ -f "$OUT/base.rules" ] && [ "$name" = compare ]; then
		if [ "$rules" = "$(cat "$OUT/base.rules")" ]; then
			record "$step" "the service tap's firewall rules" "equal to step 1's dump" "equal, $n rules" true
		else
			record "$step" "the service tap's firewall rules" "equal to step 1's dump" "differ: $(diff <(cat "$OUT/base.rules") <(printf '%s\n' "$rules") | head -6)" false
		fi
	else
		printf '%s\n' "$rules" >"$OUT/base.rules"
		record "$step" "the service tap's firewall rules" "dumped as the baseline" "$n rules" true
	fi
}

# ------------------------------------------------------------------- steps

step_0() {
	local snap n rels plan base head hdr c
	guard_probe_only "$SVC_ID" || finish 3
	snap=$(computers_snapshot) || snap=""
	n=$(printf '%s\n' "$snap" | grep -c .)
	if [ -z "$snap" ] || [ "$n" != "$(expect_computers)" ]; then
		record 0 "recorded each computer's boot epoch and running release" "$(expect_computers) computers readable on Node A" "count $n" false
	fi
	printf '%s\n' "$snap" >"$OUT/base.computers"
	rels=$(printf '%s\n' "$snap" | awk '{print $3}' | LC_ALL=C sort | uniq -c | tr '\n' ';')
	record 0 "recorded each computer's boot epoch and running release" "$(expect_computers) computers" "$(printf '%s\n' "$snap" | tr '\n' ';') releases: $rels" true
	if plan=$(deploy_plan_clear); then
		record 0 "read the refresh plan" "no Node A computer in the plan, none in flight (home-only entries are information)" "$plan" true
	else
		record 0 "read the refresh plan" "no Node A computer in the plan, none in flight" "${plan:-unreadable}" false
	fi
	if [ -n "$BASE_REF" ] && [ -n "$HEAD_REF" ]; then
		base=$("$DIGEST_CMD" "$BASE_REF" 2>/dev/null) || base=""
		head=$("$DIGEST_CMD" "$HEAD_REF" 2>/dev/null) || head=""
		if [ -n "$base" ] && [ "$base" = "$head" ]; then
			record 0 "compared guest-content-digest of base and head" "equal" "equal $base" true
		else
			record 0 "compared guest-content-digest of base and head" "equal" "base=${base:-none} head=${head:-none}" false
		fi
	else
		record 0 "compared guest-content-digest of base and head" "equal" "skipped, --base-ref and --head-ref not given" skip
	fi
	if [ -n "${CHOIR_HOST:-}" ]; then
		hdr=$(curl -sI --max-time 20 "$CHOIR_HOST/health" 2>/dev/null | tr -d '\r' | awk 'tolower($1)=="x-choir-build-commit:" {print $2}' | head -1)
		if [ -n "$EXPECT_COMMIT" ]; then
			c=false
			case "$hdr" in "$EXPECT_COMMIT"*) c=true ;; esac
			case "$EXPECT_COMMIT" in "$hdr"*) [ -n "$hdr" ] && c=true ;; esac
			record 0 "read the deployed commit from the public health header" "$EXPECT_COMMIT" "${hdr:-none}" "$c"
		else
			record 0 "read the deployed commit from the public health header" "readable" "${hdr:-none}" "$([ -n "$hdr" ] && echo true || echo skip)"
		fi
	fi
}

# placements_json: home's /internal/vmctl/placements ({site_id, sites, placements}).
placements_json() {
	rsh home placements "choir_internal_curl 'http://127.0.0.1:8083/internal/vmctl/placements' -fsS --max-time 30" lib | jq -c 'if (.placements | type) == "array" and (.sites | type) == "array" then . else error("not a placements answer") end' 2>/dev/null
}

step_preconditions() { # shared by step 1 and observe
	local step=$1 cat ceil st img_c img_s site
	cat=$(rsh home read_catalog "cat '$SERVICE_CATALOG_FILE'" | jq -c --arg n "$SVC_NAME" '.services[]? | select(.name == $n)' 2>/dev/null) || cat=""
	if [ -z "$cat" ]; then
		record "$step" "checked the declaration (precondition, a deploy declares the probe)" "home's catalog names the probe" "not declared: deploy the host configuration that declares it first" false
	fi
	ceil=$(rsh a read_ceiling "cat '$SERVICE_CEILING_FILE'" | jq -c --arg n "$SVC_NAME" '.services[$n] // empty' 2>/dev/null) || ceil=""
	if [ -z "$ceil" ]; then
		record "$step" "checked the site's ceiling file (precondition)" "Node A's ceiling names the probe" "not declared on Node A" false
	fi
	img_c=$(jqs "$cat" '.image')
	img_s=$(jqs "$ceil" '.image')
	site=$(jqs "$cat" '.site')
	if [ -n "$img_c" ] && [ "$img_c" = "$img_s" ]; then
		record "$step" "compared home's declared image with the site's ceiling" "the same image id (no deploy skew)" "equal $img_c; placed at $site" true
	else
		record "$step" "compared home's declared image with the site's ceiling" "the same image id" "home=$img_c site=$img_s" false
	fi
	CATALOG_IMAGE=$img_c
	CATALOG_SITE=$site
	# the site's own id is the one the catalog names (the declaration's site is a
	# string in nix/choir-site.nix; the site's id is its private configuration's
	# choirSite.siteId, written to /etc/choir/site-id), and home's sites table has
	# it active (home reads that table ONCE, at its start: a site not active then is
	# skipped and the probe is not placed until home's vmctl restarts)
	local sid pj st
	sid=$(rsh a site_id "cat /etc/choir/site-id" | tr -d ' \r\n') || sid=""
	if [ -n "$sid" ] && [ "$sid" = "$site" ]; then
		record "$step" "compared Node A's own site id with the catalog's site for the probe" "equal" "equal $sid" true
	else
		record "$step" "compared Node A's own site id with the catalog's site for the probe" "equal" "node a says '${sid:-unreadable}', the catalog says '$site'" false
	fi
	pj=$(placements_json) || pj=""
	st=$(printf '%s' "$pj" | jq -r --arg s "$site" '[.sites[]? | select(.site_id == $s)] | if length == 1 then .[0].state else "none" end' 2>/dev/null) || st=""
	if [ "$st" = active ] && [ "$site" != "$(printf '%s' "$pj" | jq -r '.site_id // ""' 2>/dev/null)" ]; then
		record "$step" "read the site's state in home's sites table" "active, and not home itself" "$site is active" true
	else
		record "$step" "read the site's state in home's sites table" "active, and not home itself" "state '${st:-unreadable}' for $site" false
	fi
}

step_1() {
	local pl epoch
	step_preconditions 1
	# the placements route lists computers only; the probe's row is read from home's control database
	local rows rid rsite rstate repoch
	if ! rows=$(service_rows); then
		record 1 "read the probe's placement through home" "a placed row for the probe at the catalog's site" "unreadable (set PROOF_HOME_SQL to a read-only command on home)" false
	fi
	epoch=""
	while IFS='|' read -r rid rsite rstate repoch; do
		[ "$rid" = "$SVC_ID" ] && [ "$rsite" = "$CATALOG_SITE" ] && [ "$rstate" = placed ] && epoch=$repoch
	done <<<"$rows"
	if [ -z "$epoch" ]; then
		record 1 "read the probe's placement through home" "a placed row for the probe at the catalog's site" "none (home has not placed it yet)" false
	fi
	if poll_status ".running == true and (.unknown // false) == false and .healthy == true and .boot_epoch == 1 and .obeyed_epoch == ${epoch:-0} and .running_image == \"$CATALOG_IMAGE\""; then
		record 1 "waited for the probe to be placed and started" "healthy, RunningImage the declared id, BootEpoch 1, ObeyedEpoch the placement epoch ${epoch:-?}" "$(status_line)" true
	else
		record 1 "waited for the probe to be placed and started" "healthy, RunningImage the declared id, BootEpoch 1, ObeyedEpoch the placement epoch ${epoch:-?}" "$(status_line)" false
	fi
	printf '%s\n' "$STATUS" >"$OUT/base.service"
	check_rules 1 baseline
	check_reach 1
	assert_computers_same 1 "after the start"
}

load_service_base() {
	[ -f "$OUT/base.service" ] || record "$1" "loaded the service baseline" "step 1's baseline file" "missing: run step 1 first" false
	SBASE=$(cat "$OUT/base.service")
	SBASE_EPOCH=$(jqs "$SBASE" '.boot_epoch')
	SBASE_IMAGE=$(jqs "$SBASE" '.running_image')
	SBASE_PID=$(jqs "$SBASE" '.pid')
}

# mutating STEP WHAT: the guard every mutating act goes through. The id is
# checked; the six computers are asserted before (the caller asserts after).
mutating() {
	guard_probe_only "$SVC_ID" || finish 3
	out "ACT: $2"
	assert_computers_same "$1" "before: $2"
}

restart_controller() { # ROLE STEP
	safe_word "$UNIT_VMCTL" || finish 3
	case "$UNIT_VMCTL" in *vmctl*) ;; *) out "REFUSED: the unit to restart must be a vmctl unit"; finish 3 ;; esac
	if [ "$1" = a ]; then rsh a ctl_restart_a "systemctl restart '$UNIT_VMCTL'"; else rsh home ctl_restart_home "systemctl restart '$UNIT_VMCTL'"; fi
}

step_2() {
	load_service_base 2
	mutating 2 "restart Node A's controller (the vmctl unit)"
	restart_controller a >/dev/null 2>&1 || true
	# U13: the site's 30 s NotBefore window after a restart; poll until it answers.
	if poll_status ".running == true and (.unknown // false) == false and .healthy == true"; then :; fi
	if [ "$(jqs "$STATUS" '.pid')" = "$SBASE_PID" ] && [ "$(jqs "$STATUS" '.boot_epoch')" = "$SBASE_EPOCH" ] && [ "$(jqs "$STATUS" '.running_image')" = "$SBASE_IMAGE" ]; then
		record 2 "restarted Node A's controller" "same Firecracker pid, same BootEpoch ($SBASE_EPOCH), same RunningImage" "$(status_line) pid_same=true" true
	else
		record 2 "restarted Node A's controller" "same Firecracker pid, same BootEpoch ($SBASE_EPOCH), same RunningImage" "$(status_line) base_pid_match=$([ "$(jqs "$STATUS" '.pid')" = "$SBASE_PID" ] && echo true || echo false)" false
	fi
	check_reach 2
	check_rules 2 compare
	assert_computers_same 2 "after the controller restart"
}

step_3() {
	local drill=${PROOF_DRILL_COMPUTER:-}
	load_service_base 3
	[ -n "$drill" ] || record 3 "checked after the drill computer's restart in place" "PROOF_DRILL_COMPUTER names the restarted computer" "not named" false
	safe_word "$drill" || finish 3
	STATUS=$(read_service_status)
	local snap now_epoch base_epoch
	snap=$(computers_snapshot) || snap=""
	now_epoch=$(printf '%s\n' "$snap" | awk -v d="$drill" '$1==d {print $2}')
	base_epoch=$(awk -v d="$drill" '$1==d {print $2}' "$OUT/base.computers")
	if [ -n "$now_epoch" ] && [ -n "$base_epoch" ] && [ "$now_epoch" -gt "$base_epoch" ]; then
		record 3 "confirmed the drill computer restarted" "its boot epoch rose above step 0's ($base_epoch)" "now $now_epoch" true
	else
		record 3 "confirmed the drill computer restarted" "its boot epoch rose above step 0's (${base_epoch:-?})" "now ${now_epoch:-unreadable}" false
	fi
	if [ "$(jqs "$STATUS" '.boot_epoch')" = "$SBASE_EPOCH" ] && [ "$(jqs "$STATUS" '.running')" = true ] && [ "$(jqs "$STATUS" '.unknown // false')" = false ]; then
		record 3 "read the service after the computer's restart" "BootEpoch unchanged ($SBASE_EPOCH), still running" "$(status_line)" true
	else
		record 3 "read the service after the computer's restart" "BootEpoch unchanged ($SBASE_EPOCH), still running" "$(status_line)" false
	fi
	check_reach 3
	check_rules 3 compare
	assert_computers_same 3 "after the drill restart (the drill computer excepted)" "$drill"
	printf '%s\n' "$snap" >"$OUT/base.computers"
}

step_4() {
	load_service_base 4
	STATUS=$(read_service_status)
	if [ "$(jqs "$STATUS" '.boot_epoch')" = "$SBASE_EPOCH" ] && [ "$(jqs "$STATUS" '.running_image')" = "$SBASE_IMAGE" ] && [ "$(jqs "$STATUS" '.running')" = true ] && [ "$(jqs "$STATUS" '.unknown // false')" = false ]; then
		record 4 "read the service after a deploy with no image change" "BootEpoch unchanged ($SBASE_EPOCH), same image" "$(status_line)" true
	else
		record 4 "read the service after a deploy with no image change" "BootEpoch unchanged ($SBASE_EPOCH), same image" "$(status_line)" false
	fi
	assert_computers_same 4 "after the no-change deploy"
}

step_5() {
	local plan base head log nwait first
	load_service_base 5
	[ -n "$SINCE" ] || record 5 "needs --since" "the time the deploy began" "not given" false
	if poll_status ".running == true and (.unknown // false) == false and .healthy == true and .boot_epoch > $SBASE_EPOCH and .running_image != \"$SBASE_IMAGE\""; then
		record 5 "read the service after the probe.nix-only deploy" "a new RunningImage and a higher BootEpoch than $SBASE_EPOCH" "$(status_line)" true
	else
		record 5 "read the service after the probe.nix-only deploy" "a new RunningImage and a higher BootEpoch than $SBASE_EPOCH" "$(status_line)" false
	fi
	assert_computers_same 5 "after the probe.nix-only deploy"
	if plan=$(deploy_plan_clear); then
		record 5 "read the refresh plan" "no Node A computer in the plan, none in flight" "$plan" true
	else
		record 5 "read the refresh plan" "no Node A computer in the plan, none in flight" "${plan:-unreadable}" false
	fi
	if [ -n "$BASE_REF" ] && [ -n "$HEAD_REF" ]; then
		base=$("$DIGEST_CMD" "$BASE_REF" 2>/dev/null) || base=""
		head=$("$DIGEST_CMD" "$HEAD_REF" 2>/dev/null) || head=""
		if [ -n "$base" ] && [ "$base" = "$head" ]; then
			record 5 "compared guest-content-digest of base and head" "equal" "equal $base" true
		else
			record 5 "compared guest-content-digest of base and head" "equal" "base=${base:-none} head=${head:-none}" false
		fi
	else
		record 5 "compared guest-content-digest of base and head" "equal" "skipped, --base-ref and --head-ref not given" skip
	fi
	check_reach 5
	# the deploy skew: home names the new image before Node A follows
	log=$(supervisor_log "$SINCE") || log=""
	nwait=$(printf '%s\n' "$log" | grep -c 'SERVICE-IMAGE-WAIT' || true)
	first=$(printf '%s\n' "$log" | grep 'SERVICE-IMAGE-WAIT' | head -1)
	if [ "$nwait" -ge 1 ]; then
		record 5 "read home's supervisor log for the deploy skew" "SERVICE-IMAGE-WAIT logged while the site image was old, no crash counted" "$nwait wait line(s); first: $first; order: wait lines precede boot_epoch $(jqs "$STATUS" '.boot_epoch')" true
	else
		record 5 "read home's supervisor log for the deploy skew" "SERVICE-IMAGE-WAIT logged while the site image was old" "no wait line since $SINCE" false
	fi
	if [ "$(held_row 2>/dev/null)" = free ]; then
		record 5 "read the service_state row" "not held (no crash counted by the wait)" "free" true
	else
		record 5 "read the service_state row" "not held" "held or unreadable (set PROOF_HOME_SQL)" skip
	fi
	printf '%s\n' "$STATUS" >"$OUT/base.service"
}

# kill_service_pid PID: verify on the host that PID is the one process whose
# argv carries this service's --id, then SIGKILL that pid and no other.
kill_service_pid() {
	guard_probe_only "$SVC_VMID" || return 3
	case "$1" in '' | *[!0-9]*) return 3 ;; esac
	rsh a kill_service "
vmid='$SVC_VMID'; pid='$1'
pids=\$(pgrep -f -- \"--id \$vmid\" 2>/dev/null)
[ \"\$pids\" = \"\$pid\" ] || { echo MISMATCH; exit 1; }
kill -KILL \"\$pid\" && echo KILLED
" | grep -q KILLED
}

# hold_iters: how many looks cover PROOF_HOLD_WAIT seconds (default 150, at least three
# supervisor ticks: it decides after two looks on 30 s ticks, so a hold lands about a
# minute after the fourth kill). With a zero sleep (the selftest) it is PROOF_POLL_MAX.
hold_iters() {
	local sl=${PROOF_POLL_SLEEP:-5} w=${PROOF_HOLD_WAIT:-150}
	if [ "$sl" -gt 0 ] 2>/dev/null; then echo $(((w + sl - 1) / sl)); else echo "${PROOF_POLL_MAX:-120}"; fi
}

# watch_stopped WANT [until-hold]: look at the probe once per poll for the whole wait. Every
# look must find it stopped (not unknown) at BootEpoch WANT: a restart is the failure, never
# something to wait through. With until-hold the wait ends at the first look that finds
# both a SERVICE-HELD line in home's log and the service_state row held; without it the
# wait runs to the end and the row must be held at the last look. Sets STATUS, HOLD_LOG,
# HOLD_ROW. Returns 0 (held, stayed stopped), 1 (the hold never appeared) or 2 (it moved).
watch_stopped() {
	local want=$1 mode=${2:-} i=0 max
	max=$(hold_iters)
	HOLD_LOG="" HOLD_ROW=unreadable
	while [ "$i" -lt "$max" ]; do
		STATUS=$(read_service_status)
		if [ "$(jqs "$STATUS" '.running')" != false ] || [ "$(jqs "$STATUS" '.unknown // false')" != false ] || [ "$(jqs "$STATUS" '.boot_epoch')" != "$want" ]; then
			return 2
		fi
		HOLD_LOG=$(supervisor_log "$SINCE") || HOLD_LOG=""
		HOLD_ROW=$(held_row 2>/dev/null) || HOLD_ROW=unreadable
		if [ "$mode" = until-hold ] && [ "$HOLD_ROW" = held ] && printf '%s\n' "$HOLD_LOG" | grep -q 'SERVICE-HELD'; then return 0; fi
		i=$((i + 1))
		sleep "${PROOF_POLL_SLEEP:-5}"
	done
	if [ "$mode" != until-hold ] && [ "$HOLD_ROW" = held ]; then return 0; fi
	return 1
}

step_6() {
	local k t0 t1 pid want held log nheld stop_seen
	load_service_base 6
	[ -n "$SINCE" ] || SINCE=$(date -u -v-5M '+%Y-%m-%d %H:%M:%S UTC' 2>/dev/null || date -u -d '5 minutes ago' '+%Y-%m-%d %H:%M:%S UTC')
	STATUS=$(read_service_status)
	if [ "$(jqs "$STATUS" '.running')" != true ] || [ "$(jqs "$STATUS" '.unknown // false')" != false ] || [ "$(jqs "$STATUS" '.healthy')" != true ]; then
		record 6 "read the service before the kills" "running and healthy" "$(status_line)" false
	fi
	SBASE_EPOCH=$(jqs "$STATUS" '.boot_epoch')
	if [ "$(held_row 2>/dev/null)" != free ]; then
		record 6 "read the service_state row before the kills" "readable and not held (set PROOF_HOME_SQL)" "$(held_row 2>&1 || echo unreadable)" false
	fi
	t0=$(date +%s)
	for k in 1 2 3 4; do
		pid=$(jqs "$STATUS" '.pid')
		mutating 6 "kill the probe's Firecracker (kill $k of 4, pid read just now)"
		if kill_service_pid "$pid"; then
			record 6 "killed the probe's Firecracker, kill $k of 4" "the one process of the probe was killed" "killed" true
		else
			record 6 "killed the probe's Firecracker, kill $k of 4" "the one process of the probe was killed" "refused or not the one process" false
		fi
		if [ "$k" -lt 4 ]; then
			want=$((SBASE_EPOCH + k))
			# the supervisor restarts after two looks (30 s ticks)
			if poll_status ".running == true and (.unknown // false) == false and .healthy == true and .boot_epoch == $want"; then
				record 6 "waited for the supervisor's restart $k" "BootEpoch $want, healthy" "$(status_line)" true
			else
				record 6 "waited for the supervisor's restart $k" "BootEpoch $want, healthy" "$(status_line)" false
			fi
			assert_computers_same 6 "after kill $k"
		fi
	done
	t1=$(date +%s)
	if [ $((t1 - t0)) -gt 3600 ]; then
		record 6 "the four kills" "inside one hour" "took $((t1 - t0)) s" false
	fi
	want=$((SBASE_EPOCH + 3))
	# the fourth kill must be left stopped: down for a settle, never up again
	stop_seen=1
	if poll_status ".running == false and (.unknown // false) == false and .boot_epoch == $want"; then
		sleep "${PROOF_POLL_SLEEP:-5}"
		STATUS=$(read_service_status)
		[ "$(jqs "$STATUS" '.running')" = false ] && [ "$(jqs "$STATUS" '.unknown // false')" = false ] && stop_seen=0
	fi
	if [ "$stop_seen" = 0 ]; then
		record 6 "read the service after the fourth kill" "exactly three restarts (BootEpoch $want), left stopped (not unknown)" "$(status_line)" true
	else
		record 6 "read the service after the fourth kill" "exactly three restarts (BootEpoch $want), left stopped (not unknown)" "$(status_line)" false
	fi
	# the supervisor decides after two looks on 30 s ticks: wait for the hold, and fail on any
	# restart during the wait
	local wrc=0
	watch_stopped "$want" until-hold || wrc=$?
	log=$HOLD_LOG held=$HOLD_ROW
	nheld=$(printf '%s\n' "$log" | grep -c 'SERVICE-HELD' || true)
	if [ "$wrc" = 2 ]; then
		record 6 "waited for the hold with the service stopped" "stopped at BootEpoch $want for the whole wait" "it moved: $(status_line)" false
	fi
	if [ "$nheld" -ge 1 ]; then
		record 6 "read home's log" "a SERVICE-HELD line" "$nheld line(s): $(printf '%s\n' "$log" | grep SERVICE-HELD | head -1)" true
	else
		record 6 "read home's log" "a SERVICE-HELD line" "none since $SINCE, after $(hold_iters) looks" false
	fi
	if [ "$held" = held ]; then
		record 6 "read the service_state row" "held_at set" "$held" true
	else
		record 6 "read the service_state row" "held_at set" "$held" false
	fi
	assert_computers_same 6 "after the hold"
	# the hold persists across a restart of home's vmctl
	mutating 6 "restart home's controller (the vmctl unit) to see the hold persist"
	restart_controller home >/dev/null 2>&1 || true
	local i=0
	while [ "$i" -lt "${PROOF_POLL_MAX:-120}" ]; do
		held=$(held_row 2>/dev/null) || held=unreadable
		[ "$held" != unreadable ] && break
		i=$((i + 1))
		sleep "${PROOF_POLL_SLEEP:-5}"
	done
	# two supervisor ticks and the NotBefore window must pass with the service still stopped
	# and held: every look in the whole wait is one, a restart at any look is the failure
	wrc=0
	watch_stopped "$want" || wrc=$?
	held=$HOLD_ROW
	if [ "$wrc" = 0 ]; then
		record 6 "read the service after home's controller restarted" "still held and stopped, BootEpoch $want (the supervisor did not restart it)" "row=$held; $(status_line)" true
	else
		record 6 "read the service after home's controller restarted" "still held and stopped, BootEpoch $want, at every look in $(hold_iters) looks" "row=$held; $(status_line)" false
	fi
	assert_computers_same 6 "after home's controller restart"
	out "NOTE: the probe is left held. Clearing a hold is an operator act (S7a); this script does not change configuration or state."
}

step_7() {
	STATUS=$(read_service_status)
	local sf
	sf=$(jqs "$STATUS" '.stopped_at // 0')
	if [ "$(jqs "$STATUS" '.running')" = false ] && [ "$(jqs "$STATUS" '.unknown // false')" = false ] && [ "${sf:-0}" -ge "$(jqs "$STATUS" '.obeyed_epoch // 0')" ] && [ "${sf:-0}" -gt 0 ]; then
		record 7 "read the service after the entry was removed (the stop)" "stopped (not unknown) with a floor, StoppedAt >= ObeyedEpoch" "$(status_line)" true
	else
		record 7 "read the service after the entry was removed (the stop)" "stopped (not unknown) with a floor, StoppedAt >= ObeyedEpoch" "$(status_line)" false
	fi
	if [ -f "$OUT/s7.stamp" ]; then
		if [ "$(cat "$OUT/s7.stamp")" = "$(jqs "$STATUS" '"\(.boot_epoch) \(.stopped_at)"')" ]; then
			record 7 "second look after the second deploy" "it stays stopped, unchanged" "unchanged" true
		else
			record 7 "second look after the second deploy" "it stays stopped, unchanged" "changed from the first look: $(cat "$OUT/s7.stamp")" false
		fi
	else
		jqs "$STATUS" '"\(.boot_epoch) \(.stopped_at)"' >"$OUT/s7.stamp"
		out "NOTE: run --steps 7 again after the second deploy for the second look."
	fi
	assert_computers_same 7 "after the stop"
}

# observe: only reads.
observe() {
	local snap n ret
	guard_probe_only "$SVC_ID" || finish 3
	snap=$(computers_snapshot) || snap=""
	n=$(printf '%s\n' "$snap" | grep -c .)
	if [ -n "$snap" ]; then
		printf '%s\n' "$snap" >"$OUT/observe.computers"
		record observe.computers "read each computer's boot epoch and running release" "$(expect_computers) computers" "count $n: $(printf '%s\n' "$snap" | tr '\n' ';')" "$([ "$n" = "$(expect_computers)" ] && echo true || echo false)"
	else
		record observe.computers "read each computer's boot epoch and running release" "$(expect_computers) computers" "unreadable" false
	fi
	# Read BEFORE the deploy that gives home its catalog: the first authoritative catalog home
	# reads tombstones and then stops any service row it does not name, so after that deploy a
	# stale row is already gone and cannot be reported. Run --observe before it.
	# the placements route lists computers only, so the service rows are read from the control database
	local rows stale rid rsite rstate repoch
	if rows=$(service_rows); then
		stale=""
		while IFS='|' read -r rid rsite rstate repoch; do
			[ -n "$rid" ] && [ "$rid" != "$SVC_ID" ] && [ "$rstate" != removed ] && stale="${stale:+$stale,}$rid"
		done <<<"$rows"
	else
		stale="unreadable"
	fi
	if [ -z "$stale" ]; then
		record observe.stale "read the service placements for rows the catalog does not name" "none (a row the catalog does not name is stopped when home first reads it)" "none" true
	else
		record observe.stale "read the service placements for rows the catalog does not name" "none" "${stale:-unreadable}" false
	fi
	STATUS=$(read_service_status)
	if [ "$(jqs "$STATUS" '.unknown // false')" = true ]; then
		# unknown is reported as unknown; it is not a verdict of "stopped"
		record observe.service "read the service status" "an answer (running or stopped, not unknown)" "UNKNOWN: $(jqs "$STATUS" '.why // "the process table or health could not be read"'); not read as stopped" false
	fi
	record observe.service "read the service status" "an answer" "$(status_line)" true
	local rules rn
	rules=$(tap_rules) || rules=""
	rn=$(printf '%s\n' "$rules" | grep -c .)
	record observe.rules "read the service tap's firewall rules" "rules naming the tap" "$rn rules: $(printf '%s\n' "$rules" | tr '\n' ';')" "$([ "$rn" -gt 0 ] && echo true || echo false)"
	check_reach observe.reach
	ret=$(rsh a retention "systemctl show '$SERVICE_UNIT_RETENTION.service' -p Result -p ActiveState -p ExecMainStatus -p ExecMainStartTimestamp" 2>/dev/null | tr '\n' ' ')
	# a oneshot that has not run yet reports Result=success: a run is a start time
	case "$ret" in
	*"Result=success"*)
		if printf '%s' "$ret" | grep -q 'ExecMainStartTimestamp=[^ ]'; then
			record observe.retention "read the retention unit's last result" "Result=success after a run" "$ret" true
		else
			record observe.retention "read the retention unit's last result" "Result=success after a run" "never ran: $ret" false
		fi ;;
	*) record observe.retention "read the retention unit's last result" "Result=success" "${ret:-unreadable}" false ;;
	esac
	local plan
	step_preconditions observe.declaration
	if plan=$(deploy_plan_clear); then
		record observe.plan "read the refresh plan" "no Node A computer in the plan, none in flight" "$plan" true
	else
		record observe.plan "read the refresh plan" "informational: the plan is not empty or unreadable" "${plan:-unreadable}" skip
	fi
}

# ------------------------------------------------------------- selftest

selftest() {
	local fx=$ROOT/scripts/fixtures/service-vm-proof tmp rc fails=0 name
	[ -d "$fx" ] || { echo "no fixtures at $fx" >&2; exit 2; }
	tmp=$(mktemp -d "${TMPDIR:-/tmp}/service-vm-proof.XXXXXX") || exit 2
	trap 'rm -rf "$tmp"' EXIT
	chmod +x "$fx"/bin/*
	export PROOF_NODE_A=fixture-node-a PROOF_HOME=fixture-home CHOIR_HOST=https://fixture.invalid
	export PROOF_POLL_MAX=6 PROOF_POLL_SLEEP=0 PROOF_EXPECT_COMPUTERS=6
	export PROOF_REACH_PUBLIC4=203.0.113.9:443 PROOF_REACH_PUBLIC6=2001:db8::9:443 PROOF_REACH_PEER=10.77.0.2:8080
	export PROOF_HOME_SQL=fixture-sql PROOF_SERVICE_GUEST_URL=http://10.77.0.2:8085
	export PATH="$fx/bin:$PATH" PROOF_DIGEST_CMD="$fx/bin/digest"

	run_case() { # NAME EXPECTED_EXIT ARGS...  (knobs are files created by the case's setup)
		local cname=$1 want=$2 w="$tmp/$1" o
		shift 2
		SVP_WORLD=$w
		export SVP_WORLD
		mkdir -p "$w/out"
		cp "$fx"/world/* "$w/"
		[ -n "${CASE_SETUP:-}" ] && eval "$CASE_SETUP"
		bash "$SELF" "$@" --out "$w/out" >"$w/stdout" 2>&1
		rc=$?
		if [ "$rc" = "$want" ]; then echo "ok   $cname (exit $rc)"; else echo "FAIL $cname: exit $rc, wanted $want"; tail -8 "$w/stdout"; fails=$((fails + 1)); fi
	}
	expect_out() { # NAME PATTERN: the output of a case matches
		if grep -q -- "$2" "$tmp/$1/stdout"; then echo "ok   $1 output has: $2"; else echo "FAIL $1 output lacks: $2"; tail -6 "$tmp/$1/stdout"; fails=$((fails + 1)); fi
	}
	expect_no() { # NAME PATTERN: absent
		if grep -q -- "$2" "$tmp/$1/stdout" "$tmp/$1/out/result.jsonl" 2>/dev/null; then echo "FAIL $1 output has: $2"; fails=$((fails + 1)); else echo "ok   $1 output has no: $2"; fi
	}

	# 1. the all-pass path, observe and full steps 0,1,2,6
	CASE_SETUP=""
	run_case observe 0 --observe
	CASE_SETUP="touch \$w/knob.observe_ready"
	run_case allpass 0 --full --steps 0,1,2,6 --base-ref HEAD --head-ref HEAD --expect-commit abc1234
	expect_out allpass "RESULT: PASS"
	expect_out allpass "SERVICE-HELD"
	jq -e -s 'map(select(.step != null)) | length > 20 and all(.[]; has("step") and has("expectation") and has("observed") and has("pass"))' "$tmp/allpass/out/result.jsonl" >/dev/null && echo "ok   allpass result file is JSON lines with the four keys" || { echo "FAIL allpass result file"; fails=$((fails + 1)); }

	# 2. a computer's boot epoch changed during step 2: must fail and stop
	CASE_SETUP="touch \$w/knob.computer_epoch_moves_on_ctl_restart"
	run_case epoch-changed 1 --full --steps 0,1,2,6 --base-ref HEAD --head-ref HEAD
	expect_out epoch-changed "FAIL"
	expect_no epoch-changed "STEP 6"

	# 3. a service tap that reaches something: must fail
	CASE_SETUP="cp \$w/reach_open.json \$w/reach.json"
	run_case reach-open 1 --full --steps 0,1,2,6 --base-ref HEAD --head-ref HEAD
	expect_out reach-open "all 5 targets denied"
	# the answer that omits a target is not "denied" either
	CASE_SETUP="cp \$w/reach_short.json \$w/reach.json"
	run_case reach-short 1 --full --steps 0,1,2,6 --base-ref HEAD --head-ref HEAD

	# 4. an unknown status is not read as stopped (step 7 wants stopped)
	CASE_SETUP="touch \$w/knob.stopped_service; touch \$w/knob.status_unknown"
	run_case unknown-not-stopped 1 --full --steps 0,7
	expect_out unknown-not-stopped "UNKNOWN\|unknown=true"
	CASE_SETUP="touch \$w/knob.stopped_service"
	run_case stopped 0 --full --steps 0,7

	# 4b. each reader reads what the deployed hosts really hold (K6 S1): the site's
	# record is .site-instructions.json; a missing one, or a record that is null,
	# is a failure, never an empty list of computers
	CASE_SETUP="touch \$w/knob.record_missing"
	run_case record-missing 1 --observe
	expect_out record-missing "unreadable"
	# a records directory the host does not use reads as unreadable, never as an empty record
	PROOF_RECORDS_DIR=/var/lib/elsewhere CASE_SETUP="" run_case records-dir-elsewhere 1 --observe
	expect_out records-dir-elsewhere "unreadable"
	CASE_SETUP="touch \$w/knob.record_null_vm"
	run_case record-null-vm 1 --observe
	CASE_SETUP="touch \$w/knob.retention_never_ran"
	run_case retention-never-ran 1 --observe
	expect_out retention-never-ran "never ran"
	# the default tap is the one the service tap netns proof names (the Go test checks that one)
	want_tap=$(sed -n 's/^TAP=\([a-z0-9-]*\).*/\1/p' "$ROOT/scripts/proofs/service-tap-netns.sh" | head -1)
	if [ -n "$want_tap" ] && [ "$DEFAULT_TAP" = "$want_tap" ]; then echo "ok   the default tap is $want_tap"; else echo "FAIL the default tap is $DEFAULT_TAP, the netns proof names ${want_tap:-nothing}"; fails=$((fails + 1)); fi
	# the journal start is read as UTC (the Mac's date -u is UTC, the host's journal may not be)
	if grep -q ' UTC' "$tmp/allpass/sup_log.script" 2>/dev/null; then echo "ok   the default --since names UTC"; else echo "FAIL the default --since names no zone"; fails=$((fails + 1)); fi

	# 4c. PROOF_HOME_SQL is one plain command: an operator or a quote in it is refused, so step 6
	# cannot read the row and fails (it never reaches the kills)
	PROOF_HOME_SQL='fixture-sql; touch x' CASE_SETUP="" run_case sql-operator 1 --full --steps 0,1,6 --base-ref HEAD --head-ref HEAD
	expect_out sql-operator "unreadable (set PROOF_HOME_SQL"
	expect_no sql-operator "STEP 6"

	# 4d. the declaration must agree with the host (K6 S1): Node A's own site id is the catalog's site,
	# home's sites table has it active, and no stale service row waits to be stopped
	CASE_SETUP="touch \$w/knob.site_id_mismatch"
	run_case site-id-mismatch 1 --observe
	expect_out site-id-mismatch "node a says 'node-x'"
	CASE_SETUP="touch \$w/knob.site_inactive"
	run_case site-inactive 1 --observe
	expect_out site-inactive "state 'draining'"
	CASE_SETUP="touch \$w/knob.stale_service_row"
	run_case stale-service-row 1 --observe
	expect_out stale-service-row "service:old"

	# 4d2. the service rows are read from the control database (the placements route lists
	# computers only): step 1 needs the probe's placed row, observe.stale a placed row that is
	# not the probe's, and neither passes when the rows are unreadable
	CASE_SETUP="touch \$w/knob.observe_ready"
	run_case row-present 0 --full --steps 0,1 --base-ref HEAD --head-ref HEAD
	expect_out row-present "waited for the probe to be placed and started"
	expect_no row-present "home has not placed it yet"
	CASE_SETUP="touch \$w/knob.no_probe_row"
	run_case row-absent 1 --full --steps 0,1 --base-ref HEAD --head-ref HEAD
	expect_out row-absent "home has not placed it yet"
	CASE_SETUP="" PROOF_HOME_SQL="" run_case row-sql-unset-step1 1 --full --steps 0,1 --base-ref HEAD --head-ref HEAD
	expect_out row-sql-unset-step1 "unreadable (set PROOF_HOME_SQL"
	CASE_SETUP="touch \$w/knob.sql_unreadable"
	run_case row-sql-fails-step1 1 --full --steps 0,1 --base-ref HEAD --head-ref HEAD
	expect_out row-sql-fails-step1 "unreadable (set PROOF_HOME_SQL"
	CASE_SETUP="" PROOF_HOME_SQL="" run_case stale-unreadable 1 --observe
	expect_out stale-unreadable "observed: unreadable"
	CASE_SETUP="touch \$w/knob.removed_service_row"
	run_case stale-removed-row-ok 0 --observe
	expect_no stale-removed-row-ok "service:gone"

	# 4d3. the hold is waited for (the supervisor decides after two looks on 30 s ticks), and a
	# restart during the wait is a failure
	CASE_SETUP="touch \$w/knob.hold_late"
	run_case hold-late 0 --full --steps 0,1,6 --base-ref HEAD --head-ref HEAD
	expect_out hold-late "SERVICE-HELD"
	CASE_SETUP="touch \$w/knob.hold_never"
	run_case hold-never 1 --full --steps 0,1,6 --base-ref HEAD --head-ref HEAD
	expect_out hold-never "none since"
	CASE_SETUP="touch \$w/knob.restart_in_wait"
	run_case restart-in-wait 1 --full --steps 0,1,6 --base-ref HEAD --head-ref HEAD
	expect_out restart-in-wait "it moved"

	# 4d4. the refresh-plan precondition is scoped to Node A (the paper is a standing candidate on
	# home): a home-only entry passes and is printed; an entry of Node A's, in any of the plan's three
	# lists, or a walk with a Node A member, or a Node A computer in motion, or a plan that cannot be
	# read, fails
	A1=computer-00000000000000000000000000000001
	HOMEC='{"vm_id":"vm-paper","computer_id":"computer-paper","warmness_class":"critical_protected"}'
	CASE_SETUP="printf '%s' '{\"candidates\":[$HOMEC],\"skipped\":[],\"pending\":[{\"vm_id\":\"vm-paper\",\"computer_id\":\"computer-paper\"}],\"ring_waiting\":[$HOMEC],\"ring_walk\":{\"id\":\"w\",\"status\":\"walking\"}}' >\$w/deploy_plan.json"
	run_case plan-home-only 0 --full --steps 0
	expect_out plan-home-only "candidates 1 (node a 0)"
	expect_out plan-home-only "ring_walk walking"
	CASE_SETUP="printf '%s' '{\"candidates\":[{\"vm_id\":\"$A1\"}],\"skipped\":[]}' >\$w/deploy_plan.json"
	run_case plan-node-a-candidate 1 --full --steps 0
	expect_out plan-node-a-candidate "candidates 1 (node a 1)"
	CASE_SETUP="printf '%s' '{\"candidates\":[$HOMEC],\"skipped\":[],\"pending\":[{\"computer_id\":\"$A1\"}]}' >\$w/deploy_plan.json"
	run_case plan-node-a-pending 1 --full --steps 0
	expect_out plan-node-a-pending "pending 1 (node a 1)"
	CASE_SETUP="printf '%s' '{\"candidates\":[],\"skipped\":[],\"ring_waiting\":[{\"vm_id\":\"$A1\"}],\"ring_walk\":{\"id\":\"w\",\"status\":\"walking\"}}' >\$w/deploy_plan.json"
	run_case plan-node-a-walking 1 --full --steps 0
	expect_out plan-node-a-walking "ring_waiting 1 (node a 1)"
	# an entry that names neither a vm nor a computer cannot be placed: it blocks
	CASE_SETUP="printf '%s' '{\"candidates\":[{}],\"skipped\":[]}' >\$w/deploy_plan.json"
	run_case plan-unplaceable 1 --full --steps 0
	CASE_SETUP="jq '.vms[\"$A1\"].phase=\"starting\"' \$w/host_state.json >\$w/hs.tmp && mv \$w/hs.tmp \$w/host_state.json"
	run_case plan-transitional-phase 1 --full --steps 0
	expect_out plan-transitional-phase "transitional phase"
	# the paper on home shares its vm id with Node A's stale stopped copy: an entry matching only a
	# stopped record (stopped at the baseline and now) is information, one matching a running record fails
	CASE_SETUP="jq '.vms[\"$A1\"].phase=\"stopped\"' \$w/host_state.json >\$w/hs.tmp && mv \$w/hs.tmp \$w/host_state.json; printf '%s' '{\"candidates\":[{\"vm_id\":\"$A1\",\"computer_id\":\"computer-paper\"}],\"skipped\":[],\"ring_walk\":{\"id\":\"w\",\"status\":\"walking\"}}' >\$w/deploy_plan.json"
	run_case plan-matches-only-stopped-record 0 --full --steps 0
	expect_out plan-matches-only-stopped-record "match only a stopped node a record"
	CASE_SETUP="printf '%s' '{\"candidates\":[{\"vm_id\":\"computer-00000000000000000000000000000002\",\"computer_id\":\"computer-paper\"}],\"skipped\":[]}' >\$w/deploy_plan.json"
	run_case plan-matches-running-record 1 --full --steps 0
	expect_out plan-matches-running-record "candidates 1 (node a 1)"
	# both phases are valid, but the phase moved after the step 0 baseline: running to stopped and
	# stopped to running each fail (a refresh in place stops a computer and boots it again)
	CASE_SETUP="printf stopped >\$w/knob.phase_flips_at_plan"
	run_case plan-phase-running-to-stopped 1 --full --steps 0
	expect_out plan-phase-running-to-stopped "off their step 0 phase"
	CASE_SETUP="jq '.vms[\"$A1\"].phase=\"stopped\"' \$w/host_state.json >\$w/hs.tmp && mv \$w/hs.tmp \$w/host_state.json; printf running >\$w/knob.phase_flips_at_plan"
	run_case plan-phase-stopped-to-running 1 --full --steps 0
	expect_out plan-phase-stopped-to-running "off their step 0 phase"
	CASE_SETUP="jq '.vms[\"$A1\"].phase=\"stopped\"' \$w/host_state.json >\$w/hs.tmp && mv \$w/hs.tmp \$w/host_state.json"
	run_case plan-stable-stopped 0 --full --steps 0
	expect_out plan-stable-stopped "1 node a records stably stopped"
	CASE_SETUP="printf 'not json' >\$w/deploy_plan.json"
	run_case plan-unreadable 1 --full --steps 0
	expect_out plan-unreadable "unreadable"
	CASE_SETUP="printf '%s' '{\"skipped\":[]}' >\$w/deploy_plan.json"
	run_case plan-no-candidates-key 1 --full --steps 0
	CASE_SETUP="printf '%s' '{\"candidates\":[],\"pending\":\"x\"}' >\$w/deploy_plan.json"
	run_case plan-pending-not-array 1 --full --steps 0

	# 4e. a tap with no rule is "no rule names the tap", not every rule (the fake answers only for the name asked)
	PROOF_SERVICE_TAP=vm-0zzzzzzzzzzz CASE_SETUP="" run_case tap-without-rules 1 --observe
	expect_out tap-without-rules "observed: 0 rules"

	# 5. the guard refuses another id
	if bash "$SELF" --guard-check service:other >"$tmp/guard.out" 2>&1; then echo "FAIL guard accepted another id"; fails=$((fails + 1)); else echo "ok   guard refuses service:other"; fi
	if bash "$SELF" --guard-check service-probe >/dev/null 2>&1; then echo "ok   guard accepts service-probe"; else echo "FAIL guard refused service-probe"; fails=$((fails + 1)); fi

	# 6. redaction: nothing from the fixtures that looks like an address or a long id survives
	for name in observe allpass epoch-changed reach-open; do
		if grep -E '203\.0\.113|2001:db8|10\.77\.|fixture-node-a|fixture-home|[0-9a-f]{16}' "$tmp/$name/stdout" "$tmp/$name/out/result.jsonl" 2>/dev/null | head -3 | grep -q .; then
			echo "FAIL $name leaked an address, an alias or a long id"
			grep -E '203\.0\.113|2001:db8|10\.77\.|fixture-node-a|fixture-home|[0-9a-f]{16}' "$tmp/$name/stdout" "$tmp/$name/out/result.jsonl" | head -3
			fails=$((fails + 1))
		else
			echo "ok   $name: no address, alias or long id in output"
		fi
	done
	if printf 'x 203.0.113.9 y 2001:db8::9 z 0123456789abcdef0123 k %s\n' "$PROOF_NODE_A" | redact | grep -E '203|2001|0123456789|fixture-node-a'; then
		echo "FAIL redact unit"; fails=$((fails + 1))
	else echo "ok   redact unit"; fi
	if [ "$fails" = 0 ]; then echo "service-vm.sh selftest: all cases passed"; exit 0; fi
	echo "service-vm.sh selftest: $fails failed"
	exit 1
}

# ------------------------------------------------------------------- main

if [ "${1:-}" = "--guard-check" ]; then
	guard_probe_only "${2:-}"
	exit $?
fi

while [ $# -gt 0 ]; do
	case "$1" in
	--observe) MODE=observe ;;
	--full) MODE=full ;;
	--selftest) MODE=selftest ;;
	--out) OUT=${2:-}; shift ;;
	--steps) STEPS=${2:-}; shift ;;
	--base-ref) BASE_REF=${2:-}; shift ;;
	--head-ref) HEAD_REF=${2:-}; shift ;;
	--since) SINCE=${2:-}; shift ;;
	--expect-commit) EXPECT_COMMIT=${2:-}; shift ;;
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

out "service VM proof, mode $MODE, $(now)"
if [ "$MODE" = observe ]; then
	observe
	finish 0
fi

[ -n "$STEPS" ] || STEPS=0,1,2,6
list=$(printf '%s' "$STEPS" | tr ',' '\n' | LC_ALL=C sort -u)
for s in $list; do
	case "$s" in [0-7]) ;; *) echo "bad step: $s" >&2; exit 2 ;; esac
done
for s in $list; do
	[ "$s" != 0 ] && [ ! -f "$OUT/base.computers" ] && [ "$s" != 0 ] && {
		out "step $s needs step 0's baseline in --out (run step 0 first, in this directory)"
		finish 2
	}
	"step_$s"
done
finish 0
