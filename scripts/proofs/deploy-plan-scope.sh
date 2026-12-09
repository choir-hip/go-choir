#!/usr/bin/env bash
# The refresh-plan precondition shared by scripts/proofs/service-vm.sh and
# scripts/proofs/service-worker.sh. Sourced, never executed. It needs the
# sourcing script's rsh, host_state and $OUT (and base.computers, written at
# step 0, as the baseline).
#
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
