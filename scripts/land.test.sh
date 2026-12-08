#!/usr/bin/env bash
# Selftest for scripts/land. Builds a throwaway git repo with a tiny Go module
# and asserts the reverse-dependency computation and the train/push mechanics.
#
# Failure list (written before the code), and how each is covered:
#   stale origin            land fetches origin first and dies if the fetch fails
#                           (untested here: needs a broken remote)
#   lane already merged     case "merged lane": skipped, and a train of only merged
#                           lanes is an empty train
#   empty train             case "empty train": exit 1, nothing pushed
#   package deleted by the  case "deleted package": a NOTE, no crash, importers are
#     change                left to go build ./... in the real run
#   test-only importer      package d imports a only from d_test.go: selected as
#                           testimporter; a _test.go change in a selects a alone
#   build-tagged files      package e imports a only in a linux-only file: still
#                           selected (graph = linux/amd64 union darwin/arm64)
#   VM unreachable          chosen: FAIL with a hint to use --local (exit 4), never
#                           a silent fallback; case "VM unreachable"
#   ssh drop mid-run        the run is detached (nohup setsid) and the poll loop
#                           tolerates LAND_POLL_FAILS consecutive failed polls;
#                           untested here (needs a real VM)
#   main moving twice       case "main moves once" (rebase + push) and case
#                           "main moves twice" (gives up, pushes nothing), via
#                           LAND_HOOK_AFTER_VERIFY
#   conflict                case "conflict": names the lane, exits 1
#   two lanes' change-log   case "change-log union": both entries kept, in lane
#     entries collide       order; a conflict anywhere else still stops (above)
#   race run of a changed   case "race shards": the runner deals agentcore into
#     agentcore in one      LAND_RACE_SHARDS shards side by side (default 4),
#     process (65 min)      builds the binary once, runs the scale tests alone;
#                           LAND_RACE_SHARDS=1 keeps the single process
#   each lane waits for the case "queue": lane 2's push waits on lane 1's green
#     last one's CI+deploy  (LAND_QUEUE_GREEN), both land; a red lane 1 stops
#     before starting       lane 2 before its push, exit 1
#   --verify actions        cases "actions": a fake gh answers for the CI run. Green only
#                           for status completed and conclusion success, and then the
#                           SAME sha is pushed to main and land-verify/* deleted; failure,
#                           cancelled, skipped, neutral are red (exit 1, main untouched);
#                           gh failing, no run for the sha, a run for another sha, a run
#                           that never finishes, are UNKNOWN (exit 5, "refused
#                           reason=actions", main untouched, branch kept); --local with
#                           --verify actions, and an unknown --verify value, are refused;
#                           a moved main is re-verified on Actions, docs-only move or not.
set -uo pipefail
here=$(cd "$(dirname "$0")" && pwd -P)
LAND=$here/land
T=$(mktemp -d "${TMPDIR:-/tmp}/land-selftest.XXXXXX")
trap 'rm -rf "$T"' EXIT
export LAND_TIMING_LOG=$T/timings.tsv   # the landings below log their step timings here, not to the real log
pass=0; failn=0
ok() { pass=$((pass+1)); echo "  ok   $1"; }
bad() { failn=$((failn+1)); echo "  FAIL $1"; shift; [ $# -gt 0 ] && printf '%s\n' "$@" | sed 's/^/       /'; }
expect() { # name expected actual
  if [ "$2" = "$3" ]; then ok "$1"; else bad "$1" "want: $2" "got:  $3"; fi
}
G() { git -c user.name=t -c user.email=t@example.com "$@"; }

# ---- the throwaway module
M=$T/m; mkdir -p "$M" && cd "$M" || exit 2
git init -q -b main . 2>/dev/null || git init -q .
mkdir a b c d e docs
echo 'module example.com/t

go 1.22' >go.mod
echo 'package a
func A() int { return 1 }' >a/a.go
echo 'package a
import "testing"
func TestA(t *testing.T) { _ = A() }' >a/a_test.go
echo 'package b
import "example.com/t/a"
func B() int { return a.A() }' >b/b.go
echo 'package c
func C() int { return 3 }' >c/c.go
echo 'package d' >d/d.go
echo 'package d
import ("testing"; "example.com/t/a")
func TestD(t *testing.T) { _ = a.A() }' >d/d_test.go
echo 'package e' >e/e.go
printf '//go:build linux\n\npackage e\nimport "example.com/t/a"\nvar _ = a.A\n' >e/e_linux.go
echo '# docs' >docs/x.md
G add -A && G commit -q -m base
base=$(git rev-parse HEAD)

sel() { # from-ref -> "rel:class" sorted, NOTE lines as note:...
  "$LAND" --select "$1" 2>&1 | awk -F'\t' '$1=="PKG"{print $2":"$3} $1=="NOTE"{print "note"}' | sort | tr '\n' ' '
}
change() { # file content msg
  mkdir -p "$(dirname "$1")"; printf '%s\n' "$2" >"$1"; G add -A; G commit -q -m "$3"
}

echo "reverse-dependency computation"
change a/a.go 'package a
func A() int { return 2 }' "change a"
expect "change a selects a,b,d(test import),e(tagged); not c" "./a:changed ./b:importer ./d:testimporter ./e:importer " "$(sel "$base")"
G reset -q --hard "$base"

change a/a_test.go 'package a
import "testing"
func TestA(t *testing.T) { _ = A() + 0 }' "test only"
expect "only a_test.go in a selects a alone" "./a:test " "$(sel "$base")"
G reset -q --hard "$base"

change a/testdata/x.txt 'x' "testdata"
expect "testdata in a selects a alone" "./a:test " "$(sel "$base")"
G reset -q --hard "$base"

change docs/y.md 'more' "docs"
expect "docs change selects nothing" "note " "$(sel "$base")"
G reset -q --hard "$base"

change c/c.go 'package c
func C() int { return 4 }' "change c"
expect "change c selects c only" "./c:changed " "$(sel "$base")"
G reset -q --hard "$base"

change go.mod 'module example.com/t

go 1.22
' "gomod"
expect "go.mod change selects every package" "./a:changed ./b:changed ./c:changed ./d:changed ./e:changed " "$(sel "$base")"
G reset -q --hard "$base"

git rm -rq c && G commit -q -m "delete c"
expect "deleted package: a note, nothing else, no crash" "note " "$(sel "$base")"
G reset -q --hard "$base"

# ---- the land flow: bare origin, a worktree, lanes
echo "train and push mechanics"
O=$T/origin.git; git init -q --bare -b main "$O" 2>/dev/null || git init -q --bare "$O"
git remote add origin "$O"; git push -q origin HEAD:main
W=$T/wt; git worktree add -q --detach "$W" origin/main
export LAND_GATES=true LAND_PRIMARY=/nonexistent LAND_POLL=1
land() { ( cd "$W" && "$LAND" "$@" 2>&1 ); }
lane() { # name file content : a lane branch off origin/main
  git checkout -q -B "$1" origin/main 2>/dev/null; mkdir -p "$(dirname "$2")"; printf '%s\n' "$3" >"$2"; G add -A; G commit -q -m "lane $1"
}
lane laneA a/a.go 'package a
func A() int { return 7 }'
lane laneC c/c.go 'package c
func C() int { return 9 }'
git checkout -q --detach "$base"

out=$(land --dry-run laneA laneC); rc=$?
expect "dry-run exits 0" 0 $rc
case "$out" in *"./b "*importer*"imports ./a (./a changed)"*) ok "dry-run names the importer and why";; *) bad "dry-run plan" "$out";; esac
case "$out" in *"./c "*changed*) ok "dry-run lists lane C's package";; *) bad "dry-run lists c" "$out";; esac
expect "dry-run pushed nothing" "$base" "$(git --git-dir="$O" rev-parse main)"

out=$(land --local laneA --no-push); rc=$?
expect "local verify of a train passes" 0 $rc
case "$out" in *"suites passed"*) ok "suites ran";; *) bad "suites ran" "$out";; esac
expect "--no-push left main alone" "$base" "$(git --git-dir="$O" rev-parse main)"

out=$(land nosuchlane); expect "unresolvable lane refused" 1 $?

out=$(land --local laneA laneC); rc=$?
expect "local land pushes" 0 $rc
newmain=$(git --git-dir="$O" rev-parse main)
expect "main advanced by the two lane commits" 2 "$(git --git-dir="$O" rev-list --count "$base..$newmain")"
case "$out" in *"Ring-Expedite: NO"*) ok "report says which commits lack Ring-Expedite";; *) bad "expedite report" "$out";; esac

out=$(land --local laneA laneC); rc=$?
expect "lane already merged: empty train, exit 1" 1 $rc
case "$out" in *"empty train"*) ok "empty train named";; *) bad "empty train message" "$out";; esac

# conflict: a lane editing the same line as main now has
git fetch -q origin main
git checkout -q -B laneX "$base" 2>/dev/null   # branched before laneA landed
printf 'package a\nfunc A() int { return 99 }\n' >a/a.go; G add -A; G commit -q -m "lane laneX"
git checkout -q --detach "$base"
out=$(land --local laneX); rc=$?
expect "conflict exits 1" 1 $rc
case "$out" in *"CONFLICT in lane 'laneX'"*) ok "conflict names the lane";; *) bad "conflict message" "$out";; esac

# a failing test: nothing is pushed
git fetch -q origin main; cur=$(git --git-dir="$O" rev-parse main)
lane laneBad a/a_test.go 'package a
import "testing"
func TestA(t *testing.T) { t.Fatal("boom") }'
out=$(land --local laneBad); rc=$?
expect "red suite exits 1" 1 $rc
case "$out" in *"FAIL"*"example.com/t/a"*|*"--- FAIL: TestA"*) ok "failing package shown";; *) bad "failure output" "$out";; esac
expect "red suite pushed nothing" "$cur" "$(git --git-dir="$O" rev-parse main)"

# main moves during the push window. mover.sh <limit> <file> advances main by one
# commit editing <file>, at most <limit> times per case (counter file).
printf '%s\n' '#!/usr/bin/env bash' 'set -e' \
  'limit=$1; file=$2; cnt=$T/mover.count; n=$(cat "$cnt" 2>/dev/null || echo 0)' \
  '[ "$n" -lt "$limit" ] || exit 0' 'echo $((n+1)) >"$cnt"' \
  'rm -rf "$T/mv"; git clone -q "$O" "$T/mv"; cd "$T/mv"' \
  'mkdir -p "$(dirname "$file")"; echo "// $RANDOM" >>"$file"' \
  'git add -A; git -c user.name=t -c user.email=t@example.com commit -q -m "mover $n"' \
  'git push -q origin HEAD:main' >"$T/mover.sh"
export T O
resetmover() { rm -f "$T/mover.count"; }
moved_run() { # lane file limit -> runs land with main moving
  resetmover
  out=$(cd "$W" && LAND_HOOK_AFTER_VERIFY="bash $T/mover.sh $3 $2" "$LAND" --local "$1" 2>&1); rc=$?
}
newlane() { git fetch -q origin main; lane "$1" b/b.go "package b
import \"example.com/t/a\"
func B() int { return a.A() + $2 }"; }

newlane laneB2 1; moved_run laneB2 docs/m.md 1
expect "main moves once (docs): rebased and pushed" 0 $rc
case "$out" in *"rebasing"*"touch nothing under test"*) ok "unrelated move skips the rerun";; *) bad "docs move" "$out";; esac
expect "a docs-only move of main still runs build and the full gates again" "2 2" "$(printf '%s\n' "$out" | grep -c 'go build \./\.\.\.') $(printf '%s\n' "$out" | grep -c 'gates (true)')"

newlane laneB4 4; moved_run laneB4 c/c.go 1
expect "main moves once (package c, not a dependency): pushed" 0 $rc
case "$out" in *"touch nothing under test"*) ok "c is not a dependency of the train";; *) bad "c move" "$out";; esac

newlane laneB5 5; moved_run laneB5 a/a.go 1
expect "main moves once (a, a dependency): pushed after rerun" 0 $rc
case "$out" in *"rerunning from the plan"*) ok "moved dependency forces the rerun";; *) bad "dependency move" "$out";; esac

newlane laneB3 3; moved_run laneB3 docs/m.md 5
expect "main moves twice: gives up" 1 $rc
case "$out" in *"moved again"*) ok "give-up message";; *) bad "twice message" "$out";; esac
expect "main moves twice: nothing of the train pushed" 0 "$(git --git-dir="$O" log --format=%s main | grep -c '^lane laneB3$')"

# VM unreachable: fail with a hint, do not fall back
git fetch -q origin main
lane laneVM c/c.go 'package c
func C() int { return 11 }'
out=$(cd "$W" && LAND_VM=nonexistent.invalid "$LAND" --verify vm laneVM 2>&1); rc=$?
expect "VM unreachable: exit 4" 4 $rc
case "$out" in *"--local"*) ok "hint names --local";; *) bad "VM hint" "$out";; esac

# change-log union: two lanes add their entry at the same place in docs/changes.md
git fetch -q origin main
printf '# What changed\n\nold\n' >"$T/cl0"
git checkout -q -B clbase origin/main 2>/dev/null; mkdir -p docs; cp "$T/cl0" docs/changes.md; G add -A; G commit -q -m "change log"; git push -q origin HEAD:main
lane laneL1 docs/changes.md '# What changed

## one

old'
lane laneL2 docs/changes.md '# What changed

## two

old'
git checkout -q --detach "$base"
out=$(land --local laneL1 laneL2); rc=$?
expect "change-log union: both lanes land" 0 $rc
git fetch -q origin main
got=$(git show origin/main:docs/changes.md | grep -c '^## \(one\|two\)$')
expect "change-log union: both entries kept" 2 "$got"
case "$(git show origin/main:docs/changes.md)" in *"<<<<<<<"*|*">>>>>>>"*) bad "markers left in the change log";; *) ok "no conflict markers";; esac

# race shards: a changed agentcore is dealt into shards on the VM
lane laneRT internal/agentcore/x.go 'package agentcore
func X() int { return 1 }'
git checkout -q --detach "$base"
out=$(land --print-runner laneRT); rc=$?
expect "print-runner exits 0" 0 $rc
case "$out" in *'SHARD_PACKAGES="./internal/agentcore"'*"TOTAL_SHARDS=4 PARALLEL_SHARDS=1"*"go-test-runtime-shards -race"*) ok "agentcore race is sharded four ways";; *) bad "race shards" "$out";; esac
case "$out" in *"go test -race -count=1 -c -o /dev/null ./internal/agentcore"*) ok "the race binary is built once first";; *) bad "warm build" "$out";; esac
case "$out" in *"./internal/agentcore -race -count=1 -timeout 30m -run"*) ok "scale tests run alone with -race";; *) bad "scale tests" "$out";; esac
case "$out" in *"-timeout 90m -p=1 ./internal/agentcore"*) bad "no single-process race run when sharded" "$out";; *) ok "no single-process race run";; esac
out=$(cd "$W" && LAND_RACE_SHARDS=1 "$LAND" --print-runner laneRT 2>&1)
case "$out" in *"go test -race -count=1 -timeout 90m -p=1 ./internal/agentcore"*) ok "LAND_RACE_SHARDS=1 keeps one process";; *) bad "one shard" "$out";; esac
out=$(cd "$W" && LAND_RACE_SHARDS=x "$LAND" --print-runner laneRT 2>&1); rc=$?
expect "a bad LAND_RACE_SHARDS is refused" 1 $rc

# queue: lane 2 starts once lane 1 is on main; its push waits for lane 1's green
QUEUE=$here/land-queue
printf '%s\n' '#!/usr/bin/env bash' 'echo "$1" >>"$T/green.calls"' 'exit "${GREEN_RC:-0}"' >"$T/green.sh"
git fetch -q origin main
lane laneQ1 c/c.go 'package c
func C() int { return 21 }'
lane laneQ2 b/b.go 'package b
import "example.com/t/a"
func B() int { return a.A() + 22 }'
git checkout -q --detach "$base"
rm -f "$T/green.calls"
out=$(cd "$W" && LAND_QUEUE_GREEN="bash $T/green.sh" LAND_QUEUE_LOGS=$T/qlogs bash "$QUEUE" --local --serial --tree "$W" laneQ1 laneQ2 2>&1); rc=$?
expect "queue: both lanes land" 0 $rc
git fetch -q origin main
q1=$(git log --format='%H %s' origin/main | awk '$2=="lane" && $3=="laneQ1"{print $1}')
q2=$(git log --format='%H %s' origin/main | awk '$2=="lane" && $3=="laneQ2"{print $1}')
expect "queue: lane 2's push waited for lane 1, then the queue for lane 2" "$q1 $q2" "$(tr '\n' ' ' <"$T/green.calls" | sed 's/ $//')"
lane laneQ3 c/c.go 'package c
func C() int { return 23 }'
lane laneQ4 b/b.go 'package b
import "example.com/t/a"
func B() int { return a.A() + 24 }'
git checkout -q --detach "$base"
out=$(cd "$W" && GREEN_RC=1 LAND_QUEUE_GREEN="bash $T/green.sh" LAND_QUEUE_LOGS=$T/qlogs2 bash "$QUEUE" --local --serial --tree "$W" laneQ3 laneQ4 2>&1); rc=$?
expect "queue: a red landing stops the queue" 1 $rc
git fetch -q origin main
expect "queue: lane 3 landed before it went red" 1 "$(git log --format=%s origin/main | grep -c '^lane laneQ3$')"
expect "queue: lane 4 was not pushed" 0 "$(git log --format=%s origin/main | grep -c '^lane laneQ4$')"
case "$out" in *"Queue stopped"*) ok "queue names the stop";; *) bad "queue stop message" "$out";; esac

# the real gates, run from a staged copy as scripts/land runs them, append their
# own line to the log the land line goes to
echo "gates line from a stage"
SG=$T/stage-gates; mkdir -p "$SG"; cp "$here/gates" "$here/land-timing.sh" "$SG/"
GR=$T/gates-repo; mkdir -p "$GR"; git -C "$GR" init -q . ; G -C "$GR" commit -q --allow-empty -m x
( cd "$GR" && LAND_TIMING_LOG=$T/gates-stage.tsv GATES_JOBS=4 bash "$SG/gates" >/dev/null 2>&1 )
expect "the real gates run from a staged copy append a gates line with per-check seconds" "yes" \
  "$(awk -F'\t' '$1=="gates" && $8 ~ /:[0-9]+\|/{n++} END{print (n==1)?"yes":"no"}' "$T/gates-stage.tsv" 2>/dev/null)"
# land hands its own log path to the gates, so both lines go to the same file even by default
printf '%s\n' '#!/usr/bin/env bash' 'printf %s "$LAND_TIMING_LOG" >"$T/gate.sawlog"' >"$T/gate-log.sh"; chmod +x "$T/gate-log.sh"
git fetch -q origin main
lane laneGL c/c.go 'package c
func C() int { return 31 }'
git checkout -q --detach "$base"
HG=$T/home-gl; mkdir -p "$HG"
out=$(cd "$W" && env -u LAND_TIMING_LOG HOME=$HG LAND_GATES=$T/gate-log.sh "$LAND" --local --no-push laneGL 2>&1)
expect "land passes the gates the log path its own line goes to" "$HG/.cache/go-choir/land-timings.tsv" "$(cat "$T/gate.sawlog" 2>/dev/null)"

# landed lanes: the advice printed after a push, and nothing ever removed
echo "landed lanes"
git fetch -q origin main
lane laneR1 c/r1.go 'package c
var R1 = 1'
lane laneS1 c/s1.go 'package c
var S1 = 1'
git checkout -q --detach "$base"
git worktree add -q "$T/lw-r1" laneR1; echo stray >"$T/lw-r1/stray.txt"   # a dirty lane tree: still only advice
# main gets laneS1's commit under another hash, so laneS1 is skipped
git -C "$T" clone -q "$O" "$T/pre" 2>/dev/null; ( cd "$T/pre" && git fetch -q "$M" laneS1 && git -c user.name=t -c user.email=t@example.com cherry-pick "$(git -C "$M" rev-parse laneS1)" >/dev/null 2>&1 && git push -q origin HEAD:main ); rm -rf "$T/pre"
out=$(land --local laneR1 laneS1); rc=$?
expect "the landing succeeds with a skipped lane" 0 $rc
case "$out" in *"land: landed: laneR1; remove it with: (cd /nonexistent && lane rm laneR1 --force)"*) ok "a landed lane gets its removal command";; *) bad "removal command" "$out";; esac
case "$out" in *"laneS1 was not fully landed here"*"do not remove it"*) ok "a skipped lane gets a do-not-remove line";; *) bad "do-not-remove line" "$out";; esac
expect "nothing was removed: the branch, the tree and its file are there" "laneR1 stray" "$(git -C "$M" rev-parse --verify -q laneR1 >/dev/null && echo laneR1) $(cat "$T/lw-r1/stray.txt")"

# --verify actions: a fake gh stands in for GitHub. the unfiltered run list shows a run of "<sha of
# origin's B>" once the branch B exists (FAKE_NORUN=1: nothing; FAKE_OTHERSHA=1: a different sha;
# FAKE_LISTFAIL=1: fails); `run view` answers FAKE_STATUS/FAKE_CONCL (FAKE_INPROG=N: N polls of in_progress first).
echo "actions verify"
cat >"$T/fakegh" <<'FAKE'
#!/usr/bin/env bash
echo "$*" >>"$T/gh.calls"
case "$1 $2" in
  "run list") echo "fake gh: scripts/land never asks a filtered 'run list' (GitHub's filtered listing was stale on 2026-12-08)" >&2; exit 2 ;;
  "api repos/"*)
    # GitHub's UNFILTERED run list (scripts/gh-run-for-sha): FAKE_LANE_RUN is one push run of the head sha on lane/x (an in-progress
    # run turns green after FAKE_INPROG polls); every land-verify/* branch on origin has a CI run of its own sha, ids from 4242;
    # FAKE_MAXID adds an older-looking run with that id; FAKE_NORUN: no candidate run; FAKE_OTHERSHA: the candidate's run is of another sha.
    case "$*" in *branch=*|*head_sha=*|*commit=*) echo "fake gh: a filtered listing was asked for" >&2; exit 2 ;; esac
    [ "${FAKE_LISTFAIL:-0}" = 1 ] && exit 1
    case "$*" in *page=1*) ;; *) echo '{"total_count":0,"workflow_runs":[]}'; exit 0 ;; esac
    runs=""
    add() { runs="${runs:+$runs,}{\"id\":$1,\"name\":\"CI\",\"head_branch\":\"$2\",\"head_sha\":\"$3\",\"status\":\"$4\",\"conclusion\":\"$5\",\"event\":\"push\",\"run_attempt\":1,\"html_url\":\"https://example/runs/$1\"}"; }
    if [ "${FAKE_NORUN:-0}" != 1 ]; then
      # run ids grow with time and a finished run stays in the list after its branch is deleted: each land-verify/* branch gets
      # the next id (4242, 4243, ...) the first time it is listed, recorded in $T/gh.ids with its sha; every recorded run is listed.
      for ref in $(git --git-dir="$O" for-each-ref --format='%(refname:short)' 'refs/heads/land-verify/*'); do
        grep -q " $ref " "$T/gh.ids" 2>/dev/null && continue
        sha=$(git --git-dir="$O" rev-parse -q --verify "refs/heads/$ref") || continue
        last=$(awk 'BEGIN{m=4241} $1+0>m{m=$1+0} END{print m}' "$T/gh.ids" 2>/dev/null || echo 4241)
        echo "$((last+1)) $ref $sha" >>"$T/gh.ids"; echo "$sha" >"$T/cand.sha"
      done
      while read -r cid ref sha; do
        [ "${FAKE_OTHERSHA:-0}" = 1 ] && sha=$(printf 'f%.0s' $(seq 40))
        git --git-dir="$O" rev-parse -q --verify "refs/heads/$ref" >/dev/null && echo "cand-branch $ref" >>"$T/gh.calls"
        add "$cid" "$ref" "$sha" completed success
      done < <(cat "$T/gh.ids" 2>/dev/null)
    fi
    if [ -n "${FAKE_LANE_RUN:-}" ]; then
      c=$(git rev-parse HEAD)
      set -- $FAKE_LANE_RUN; stt=$1; con=${2:-}
      if [ "$stt" = in_progress ]; then n=$(cat "$T/gh.inprog" 2>/dev/null || echo 0); if [ "$n" -lt "${FAKE_INPROG:-0}" ]; then echo $((n+1)) >"$T/gh.inprog"; else stt=completed; con=success; fi; fi
      add 4100 lane/x "$c" "$stt" "$con"
    fi
    [ "${FAKE_MAXID:-0}" = 0 ] || add "$FAKE_MAXID" main "$(printf 'e%.0s' $(seq 40))" completed success
    printf '{"total_count":0,"workflow_runs":[%s]}\n' "$runs"; exit 0 ;;
  "run view")
    case "$*" in *"select("*) echo "  job go-test: failure"; exit 0 ;; esac
    case "$*" in *jobs*)
      [ "${FAKE_JOBS_FAIL:-0}" = 1 ] && exit 1
      # every job any lane can require, each success unless its name starts with a prefix in FAKE_JOBS_SKIP (| separated)
      { echo "Plan CI Lanes"; echo "Docs Truth Check"; echo "Go Vet + Test + Build"; echo "Heresy Detector"; echo "Vocabulary Gates"
        echo "Go Vet + Build"; echo "Go Test (scale, isolated load-sensitive tests)"; echo "Desk Protocol Lock"; echo "Package Modularity"
        echo "Build Frontend"; echo "Autoradio Shared-Code Tests"; echo "Receipts Index Swap Script"; echo "Boot Prune Unit Ordering"; echo "Guest Floor Digest Is Commit-Free"
        for i in 0 1 2 3 4 5 6 7; do echo "Go Test (race, non-runtime shard $i)"; echo "Go Test (race, agentcore/textureowner shard $i)"; done; } |
      while IFS= read -r n; do
        c=success; IFS='|' read -ra sk <<<"${FAKE_JOBS_SKIP:-}"
        for p in "${sk[@]}"; do [ -n "$p" ] && case "$n" in "$p"*) c=skipped ;; esac; done
        printf '%s\t%s\n' "$n" "$c"
      done; exit 0 ;; esac
    sha=$(cat "$T/cand.sha" 2>/dev/null)
    { [ "${FAKE_OTHERSHA:-0}" = 1 ] || [ "${FAKE_VIEW_OTHERSHA:-0}" = 1 ]; } && sha=$(printf 'f%.0s' $(seq 40))
    n=$(cat "$T/gh.inprog" 2>/dev/null || echo 0)
    if [ "$n" -lt "${FAKE_INPROG:-0}" ]; then echo $((n+1)) >"$T/gh.inprog"; printf 'in_progress\t\thttps://example/runs/4242\t%s\n' "$sha"; exit 0; fi
    printf '%s\t%s\thttps://example/runs/4242\t%s\n' "${FAKE_STATUS:-completed}" "${FAKE_CONCL-success}" "$sha" ;;
  "api --paginate")
    # the paginated jobs API (scripts/lane-run-green): every job any lane can require, each success unless its name
    # starts with a prefix in FAKE_JOBS_SKIP (| separated)
    [ "${FAKE_JOBS_FAIL:-0}" = 1 ] && exit 1
    names=("Plan CI Lanes" "Docs Truth Check" "Go Vet + Test + Build" "Heresy Detector" "Vocabulary Gates" "Go Vet + Build" "Go Test (scale, isolated load-sensitive tests)" "Desk Protocol Lock" "Package Modularity" "Build Frontend" "Autoradio Shared-Code Tests" "Receipts Index Swap Script" "Boot Prune Unit Ordering" "Guest Floor Digest Is Commit-Free")
    for i in 0 1 2 3 4 5 6 7; do names+=("Go Test (race, non-runtime shard $i)" "Go Test (race, agentcore/textureowner shard $i)"); done
    docs=()
    for n in "${names[@]}"; do
      c=success; IFS='|' read -ra sk <<<"${FAKE_JOBS_SKIP:-}"
      for p in "${sk[@]}"; do [ -n "$p" ] && case "$n" in "$p"*) c=skipped ;; esac; done
      docs+=("{\"name\":\"$n\",\"conclusion\":\"$c\"}")
    done
    printf '{"total_count":%s,"jobs":[%s]}\n' "${#docs[@]}" "$(IFS=,; echo "${docs[*]}")" ;;
  *) exit 2 ;;
esac
FAKE
chmod +x "$T/fakegh"
export LAND_ACTIONS_GH=$T/fakegh LAND_ACTIONS_APPEAR=3 LAND_ACTIONS_WAIT=4
cand_branches() { git --git-dir="$O" for-each-ref --format='%(refname:short)' 'refs/heads/land-verify/*' | tr '\n' ' '; }
alane() { git fetch -q origin main; lane "$1" c/c.go "package c
func C() int { return $2 }"; git checkout -q --detach "$base"; }
act() { rm -f "$T/gh.calls" "$T/gh.inprog"; out=$(cd "$W" && "$LAND" "$@" 2>&1); rc=$?; }

alane laneAx1 41
before=$(git --git-dir="$O" rev-parse main)
act --verify actions laneAx1
expect "actions: green run lands" 0 $rc
after=$(git --git-dir="$O" rev-parse main)
case "$out" in *"CI run 4242 succeeded"*) ok "green run named";; *) bad "green message" "$out";; esac
expect "actions: main got exactly one commit" 1 "$(git --git-dir="$O" rev-list --count "$before..$after")"
expect "actions: the sha on main is the sha CI ran" "$(cat "$T/cand.sha")" "$after"
cb=$(sed -n 's/^cand-branch \(land-verify\/[^ ]*\)$/\1/p' "$T/gh.calls" | head -1)
case "$cb" in land-verify/[0-9a-f]*-[0-9]*-[0-9]*) ok "the candidate branch name carries the sha, the pid and the time";; *) bad "candidate branch name" "$cb";; esac
expect "actions: the candidate branch is gone after the push" "" "$(cand_branches)"
case "$out" in *"suites run: on GitHub Actions"*) ok "plan says where the suites run";; *) bad "plan line" "$out";; esac

alane laneAx2 42
FAKE_INPROG=2 act --verify actions laneAx2
expect "actions: a run still in progress is waited for, then green" 0 $rc

for c in failure cancelled skipped neutral timed_out action_required stale ""; do
  alane "laneAxR$c" 50; cur=$(git --git-dir="$O" rev-parse main)
  FAKE_CONCL=$c act --verify actions "laneAxR$c"
  expect "actions: conclusion '$c' is red, exit 1" 1 $rc
  expect "actions: conclusion '$c' pushed nothing to main" "$cur" "$(git --git-dir="$O" rev-parse main)"
  expect "actions: conclusion '$c' leaves no candidate branch" "" "$(cand_branches)"
done
case "$out" in *"STEP FAILED"*|*"nothing pushed to main"*) ok "red names the run";; *) bad "red message" "$out";; esac

alane laneAxU 60; cur=$(git --git-dir="$O" rev-parse main)
FAKE_LISTFAIL=1 act --verify actions laneAxU
expect "actions: gh failing is unknown, exit 5" 5 $rc
expect "actions: gh failing pushed nothing to main" "$cur" "$(git --git-dir="$O" rev-parse main)"
case "$out" in *"scripts/land --verify vm"*"scripts/land --local"*) ok "unknown names the fallbacks";; *) bad "unknown message" "$out";; esac
FAKE_NORUN=1 act --verify actions laneAxU
expect "actions: no run for the sha is unknown, exit 5" 5 $rc
case "$out" in *"no CI run appeared"*) ok "the appear timeout is named";; *) bad "appear message" "$out";; esac
expect "actions: unknown pushed nothing to main" "$cur" "$(git --git-dir="$O" rev-parse main)"
expect "actions: an unknown result leaves the branch for inspection" 1 "$(cand_branches | wc -w | tr -d ' ')"
git --git-dir="$O" for-each-ref --format='%(refname)' 'refs/heads/land-verify/*' | while read -r r; do git --git-dir="$O" update-ref -d "$r"; done
FAKE_OTHERSHA=1 act --verify actions laneAxU
expect "actions: a run listed for another sha is unknown, exit 5" 5 $rc
case "$out" in *"no CI run appeared"*) ok "a run of another sha never counts as appeared";; *) bad "other sha (list)" "$out";; esac
git --git-dir="$O" for-each-ref --format='%(refname)' 'refs/heads/land-verify/*' | while read -r r; do git --git-dir="$O" update-ref -d "$r"; done
FAKE_VIEW_OTHERSHA=1 act --verify actions laneAxU
expect "actions: a run whose view shows another sha is unknown, exit 5" 5 $rc
case "$out" in *"is for ffff"*"not "*) ok "the headSha check in the run view names both shas";; *) bad "other sha (view)" "$out";; esac
expect "actions: a view for another sha pushed nothing to main" "$cur" "$(git --git-dir="$O" rev-parse main)"
git --git-dir="$O" for-each-ref --format='%(refname)' 'refs/heads/land-verify/*' | while read -r r; do git --git-dir="$O" update-ref -d "$r"; done
FAKE_MAXID=5000 act --verify actions laneAxU
expect "actions: a stale run (id <= the highest before the push) is ignored: unknown, exit 5" 5 $rc
case "$out" in *"no CI run appeared"*) ok "the stale run never counted";; *) bad "stale run" "$out";; esac
git --git-dir="$O" for-each-ref --format='%(refname)' 'refs/heads/land-verify/*' | while read -r r; do git --git-dir="$O" update-ref -d "$r"; done
FAKE_STATUS=in_progress FAKE_CONCL= act --verify actions laneAxU
expect "actions: a run that never finishes is unknown, exit 5" 5 $rc
case "$out" in *"did not finish within 4s"*) ok "the wait timeout is named, and is not the appear timeout";; *) bad "wait message" "$out";; esac
case "$out" in *"no CI run appeared"*) bad "wait timeout reported as appear" "$out";; *) ok "wait timeout is not the appear timeout";; esac
expect "actions: never finishing pushed nothing to main" "$cur" "$(git --git-dir="$O" rev-parse main)"
git --git-dir="$O" for-each-ref --format='%(refname)' 'refs/heads/land-verify/*' | while read -r r; do git --git-dir="$O" update-ref -d "$r"; done
rf=$T/actions.result; rm -f "$rf"
out=$(cd "$W" && FAKE_LISTFAIL=1 LAND_RESULT_FILE=$rf "$LAND" --verify actions laneAxU 2>&1)
expect "actions: unknown writes 'refused reason=actions'" "refused reason=actions" "$(head -n1 "$rf")"
git --git-dir="$O" for-each-ref --format='%(refname)' 'refs/heads/land-verify/*' | while read -r r; do git --git-dir="$O" update-ref -d "$r"; done

act --verify actions --local laneAxU; expect "actions: --local with --verify actions refused" 1 $rc
act --verify vm2 laneAxU; expect "actions: an unknown --verify value refused" 1 $rc
act --verify; expect "actions: --verify with no value refused" 1 $rc
act --verify=actions --no-push laneAxU
expect "actions: --no-push verifies on Actions and pushes nothing" 0 $rc
expect "actions: --no-push pushed nothing to main" "$cur" "$(git --git-dir="$O" rev-parse main)"
expect "actions: --no-push asked gh for the run" "yes" "$(grep -q '^run view' "$T/gh.calls" && echo yes || echo no)"
expect "actions: --no-push leaves no candidate branch" "" "$(cand_branches)"
# two invocations never share a branch name
act --verify actions --no-push laneAxU; b1=$(sed -n 's/^cand-branch \(land-verify\/[^ ]*\)$/\1/p' "$T/gh.calls" | head -1)
act --verify actions --no-push laneAxU; b2=$(sed -n 's/^cand-branch \(land-verify\/[^ ]*\)$/\1/p' "$T/gh.calls" | head -1)
[ -n "$b1" ] && [ "$b1" != "$b2" ] && ok "two runs of one commit use two branch names" || bad "branch names" "$b1" "$b2"
# a kept branch of an unknown run is untouched by the next run
FAKE_NORUN=1 act --verify actions laneAxU; kept=$(cand_branches)
act --verify actions --no-push laneAxU
expect "actions: an earlier run's kept branch survives a later run" "$kept" "$(cand_branches)"
git --git-dir="$O" for-each-ref --format='%(refname)' 'refs/heads/land-verify/*' | while read -r r; do git --git-dir="$O" update-ref -d "$r"; done
# docs-only: no suites, so nothing goes to Actions
git fetch -q origin main; lane laneAxD docs/ax.md 'docs'; git checkout -q --detach "$base"
act --verify actions laneAxD
expect "actions: a docs-only train lands without a CI run" 0 $rc
expect "actions: a docs-only train never called gh" "" "$(cat "$T/gh.calls" 2>/dev/null)"

# main moves after the verify: a code move reruns on Actions, a docs move does not
alane laneAxM1 71; resetmover
out=$(cd "$W" && LAND_HOOK_AFTER_VERIFY="bash $T/mover.sh 1 docs/mv.md" "$LAND" --verify actions laneAxM1 2>&1); rc=$?
expect "actions: main moves by docs only: lands" 0 $rc
expect "actions: a docs-only move reruns on Actions too (the pushed sha is the verified sha)" 2 "$(printf '%s\n' "$out" | grep -c 'CI run 42[0-9][0-9] succeeded')"
git fetch -q origin main
expect "actions: after a rebase the sha on main is the sha of the last CI run" "$(cat "$T/cand.sha")" "$(git --git-dir="$O" rev-parse main)"
alane laneAxM2 72; resetmover
out=$(cd "$W" && LAND_HOOK_AFTER_VERIFY="bash $T/mover.sh 1 a/a.go" "$LAND" --verify actions laneAxM2 2>&1); rc=$?
expect "actions: main moves by code: lands" 0 $rc
expect "actions: the sha on main is the sha of the last CI run (code move)" "$(cat "$T/cand.sha")" "$(git --git-dir="$O" rev-parse main)"
expect "actions: a code move reruns on Actions (two green runs)" 2 "$(printf '%s\n' "$out" | grep -c 'CI run 42[0-9][0-9] succeeded')"
expect "actions: no candidate branch is left behind" "" "$(cand_branches)"


# a run that finished with success is green for landing only if the jobs the change requires RAN (a skipped job is not a pass)
git fetch -q origin main; base=$(git rev-parse origin/main)
lane laneGo1 internal/q/q.go 'package q
func Q() int { return 1 }'; git checkout -q --detach "$base"; cur=$(git --git-dir="$O" rev-parse main)
FAKE_JOBS_SKIP="Go Test|Go Vet + Build" act laneGo1
expect "required jobs: success at the top with the Go jobs skipped is not green (exit 1)" 1 $rc
case "$out" in *"not green for landing"*"Go Vet + Build"*"skipped"*) ok "required jobs: the skipped Go jobs are named";; *) bad "skipped go jobs message" "$out";; esac
expect "required jobs: nothing was pushed to main" "$cur" "$(git --git-dir="$O" rev-parse main)"
expect "required jobs: the candidate branch is gone" "" "$(cand_branches)"
FAKE_JOBS_SKIP="Go Test (race, non-runtime shard 3)" act laneGo1
expect "required jobs: one skipped shard is not green either" 1 $rc
FAKE_JOBS_FAIL=1 act laneGo1
expect "required jobs: gh cannot read the jobs: unknown, exit 5" 5 $rc
expect "required jobs: unknown pushed nothing" "$cur" "$(git --git-dir="$O" rev-parse main)"
expect "required jobs: an unknown verdict keeps the candidate branch" 1 "$(cand_branches | wc -w | tr -d ' ')"
case "$out" in *"is kept on origin"*"$(cand_branches | tr -d ' ')"*) ok "required jobs: the kept branch is named";; *) bad "kept branch name" "$out";; esac
git --git-dir="$O" for-each-ref --format='%(refname)' 'refs/heads/land-verify/*' | while read -r r; do git --git-dir="$O" update-ref -d "$r"; done
# the direct shortcut: a lane run that is success with the Go jobs skipped is not taken; the candidate is tried, and it is judged the same
FAKE_LANE_RUN="completed success" FAKE_JOBS_SKIP="Go Test|Go Vet + Build" act laneGo1
expect "required jobs: a lane run with the Go jobs skipped does not stand for the lane (exit 1 after the candidate)" 1 $rc
case "$out" in *"the lane's own run is not green for landing"*"trying a candidate run"*"pushing candidate"*) ok "required jobs: the lane run was refused, then a candidate was pushed";; *) bad "lane run refused" "$out";; esac
expect "required jobs: the lane's sha is not on main" "$cur" "$(git --git-dir="$O" rev-parse main)"
FAKE_LANE_RUN="completed success" act laneGo1
expect "required jobs: a lane run whose Go jobs ran lands the lane as it is" 0 $rc
# a change with no Go work: the Go jobs may be skipped, the lanes it touches must have run
git fetch -q origin main; base=$(git rev-parse origin/main)
lane laneNoGo frontend/src/x.js 'export const x = 1'; git checkout -q --detach "$base"
FAKE_JOBS_SKIP="Go Test|Go Vet + Build|Desk Protocol|Autoradio" act laneNoGo
expect "required jobs: no Go work, Go jobs skipped, the frontend jobs ran: green and lands" 0 $rc
expect "required jobs: a landing with no Go package still got an Actions run" "yes" "$(grep -q '^run view' "$T/gh.calls" && echo yes || echo no)"
git fetch -q origin main; base=$(git rev-parse origin/main)
lane laneNoGo2 frontend/src/y.js 'export const y = 1'; git checkout -q --detach "$base"; cur=$(git --git-dir="$O" rev-parse main)
FAKE_JOBS_SKIP="Build Frontend" act laneNoGo2
expect "required jobs: the frontend change needs the frontend jobs: skipped is not green" 1 $rc
expect "required jobs: nothing pushed for it" "$cur" "$(git --git-dir="$O" rev-parse main)"
# a script-only change (no Go, no frontend): still a run, with the always-required jobs
git fetch -q origin main; base=$(git rev-parse origin/main)
lane laneScript scripts/tool.sh '#!/bin/sh'; git checkout -q --detach "$base"
act laneScript
expect "required jobs: a script-only landing gets an Actions run and lands" 0 $rc
expect "required jobs: ... and gh was asked" "yes" "$(grep -q '^run view' "$T/gh.calls" && echo yes || echo no)"

# a signal ends the run through the exit handler: lock and stage released, the candidate kept and named
git fetch -q origin main; base=$(git rev-parse origin/main)
lane laneSig c/sig.go 'package c
var Sig = 1'; git checkout -q --detach "$base"
mkdir -p "$T/sigtmp"; rm -f "$T/gh.inprog"
( cd "$W" && TMPDIR="$T/sigtmp" FAKE_STATUS=in_progress FAKE_CONCL= LAND_ACTIONS_WAIT=120 exec "$LAND" --verify actions laneSig >"$T/sig.out" 2>&1 ) &
spid=$!
n=0; until [ -n "$(cand_branches)" ] || [ $n -ge 60 ]; do sleep 1; n=$((n+1)); done
sleep 2
kill -TERM "$spid" 2>/dev/null; wait "$spid" 2>/dev/null; src=$?
expect "signal: SIGTERM ends the run with 143" 143 $src
gdir=$(git -C "$W" rev-parse --absolute-git-dir)
expect "signal: the tree's lock is released" "no" "$([ -e "$gdir/land.lock" ] && echo yes || echo no)"
expect "signal: the stage directory is removed" "0" "$(ls -d "$T"/sigtmp/land-stage.* 2>/dev/null | wc -l | tr -d ' ')"
expect "signal: the candidate branch is kept on origin" 1 "$(cand_branches | wc -w | tr -d ' ')"
case "$(cat "$T/sig.out")" in *"is kept on origin"*"$(cand_branches | tr -d ' ')"*) ok "signal: the kept branch is named";; *) bad "kept branch message" "$(cat "$T/sig.out")";; esac
git --git-dir="$O" for-each-ref --format='%(refname)' 'refs/heads/land-verify/*' | while read -r r; do git --git-dir="$O" update-ref -d "$r"; done
# a second run can take the tree after the signal
act --verify actions --no-push laneSig
expect "signal: the tree can be used again" 0 $rc

# --dry-run stops before anything is pushed; --no-push verifies (a candidate, deleted afterwards) and stops
git fetch -q origin main; base=$(git rev-parse origin/main)
lane laneDry c/dry.go 'package c
var Dry = 1'; git checkout -q --detach "$base"
act --dry-run laneDry
expect "dry-run: exit 0" 0 $rc
expect "dry-run: no candidate branch was pushed" "" "$(cand_branches)"
expect "dry-run: gh was never called" "" "$(cat "$T/gh.calls" 2>/dev/null)"
act --no-push laneDry
expect "no-push: verifies on Actions (gh asked for the run)" "yes" "$(grep -q '^run view' "$T/gh.calls" && echo yes || echo no)"
expect "no-push: the candidate is deleted afterwards" "" "$(cand_branches)"

# the required-jobs table the lander judges by was staged from its own checkout: a landed tree with another one is unknown
git fetch -q origin main; base=$(git rev-parse origin/main)
lane laneTab .github/ci-required-jobs 'always	exact	1	Plan CI Lanes'; git checkout -q --detach "$base"; cur=$(git --git-dir="$O" rev-parse main)
act laneTab
expect "table: a landed tree with a different required-jobs table is unknown (exit 5)" 5 $rc
case "$out" in *"different .github/ci-required-jobs"*) ok "table: the message says why";; *) bad "table message" "$out";; esac
expect "table: nothing pushed" "$cur" "$(git --git-dir="$O" rev-parse main)"
git --git-dir="$O" for-each-ref --format='%(refname)' 'refs/heads/land-verify/*' | while read -r r; do git --git-dir="$O" update-ref -d "$r"; done
git fetch -q origin main; base=$(git rev-parse origin/main)
git checkout -q -B laneTab2 "$base" 2>/dev/null; mkdir -p .github; cp "$here/../.github/ci-required-jobs" .github/ci-required-jobs; G add -A; G commit -q -m "lane laneTab2"; git checkout -q --detach "$base"
act laneTab2
expect "table: the same table is judged by it and lands" 0 $rc

# have_work refuses a DOCS that is not 0 or 1 (a non-docs train must never skip its verification)
hw=$(sed -n '/^have_work() {/,/^}/p' "$LAND")
out=$(bash -c 'die() { echo "$*" >&2; exit 1; }; result() { :; }; PKGS_ALL=""; GH=0; FE=0; VERIFY=actions; DOCS=; '"$hw"'; have_work' 2>&1); rc=$?
expect "have_work: an empty DOCS is refused, not read as docs-only" 1 $rc
case "$out" in *"DOCS is ''"*) ok "have_work: names the bad value";; *) bad "have_work message" "$out";; esac
out=$(bash -c 'die() { echo "$*" >&2; exit 1; }; result() { :; }; PKGS_ALL=""; GH=0; FE=0; VERIFY=actions; DOCS=0; '"$hw"'; have_work' 2>&1); rc=$?
expect "have_work: DOCS=0 on Actions is work" 0 $rc
out=$(bash -c 'die() { echo "$*" >&2; exit 1; }; result() { :; }; PKGS_ALL=""; GH=0; FE=0; VERIFY=actions; DOCS=1; '"$hw"'; have_work' 2>&1); rc=$?
expect "have_work: DOCS=1 is no work" 1 $rc

# the default is Actions; the fallbacks are chosen, never taken
alane laneAxDef 81; cur=$(git --git-dir="$O" rev-parse main)
act laneAxDef --no-push
expect "default verify is Actions (no flag): gh was asked" "yes" "$(grep -q '^run view' "$T/gh.calls" && echo yes || echo no)"
LAND_VM=nonexistent.invalid act --verify host laneAxDef; expect "--verify host is the build VM (unreachable here: exit 4)" 4 $rc
LAND_VM=nonexistent.invalid act --verify vm laneAxDef; expect "--verify vm is the build VM (unreachable here: exit 4)" 4 $rc
act --verify local --no-push laneAxDef; expect "--verify local runs the suites here" 0 $rc
case "$out" in *"suites run: locally"*) ok "--verify local says it runs locally";; *) bad "local line" "$out";; esac
expect "--verify local never asked gh" "" "$(cat "$T/gh.calls" 2>/dev/null)"
FAKE_LISTFAIL=1 act laneAxDef
expect "default verify with gh failing: unknown, exit 5" 5 $rc
case "$out" in *"scripts/land --verify vm laneAxDef"*"scripts/land --local laneAxDef"*) ok "unknown prints the exact fallback commands";; *) bad "fallback commands" "$out";; esac

# a single lane already on top of origin/main with a finished green push run of its own sha: no candidate
git fetch -q origin main; base=$(git rev-parse origin/main)
lane laneDir c/c.go 'package c
func C() int { return 91 }'; lanesha=$(git rev-parse laneDir); git checkout -q --detach "$base"
FAKE_LANE_RUN="completed success" act laneDir
expect "direct: a green lane run lands the lane as it is" 0 $rc
expect "direct: main is the lane's own sha, not a new one" "$lanesha" "$(git --git-dir="$O" rev-parse main)"
expect "direct: no candidate branch was pushed" "" "$(cand_branches)"
case "$out" in *"landing its 1 commit(s) unchanged"*"no candidate"*) ok "direct: says so";; *) bad "direct message" "$out";; esac
# scripts/gates is told to look for the lane's own green run (and decides itself: scripts/selftest-gates-covered);
# a train that is not the lane's own commits, and a docs-only change, never ask
case "$out" in *"gates (true --covered-by-lane-run)"*) ok "direct: the gates are asked to lean on the lane run";; *) bad "direct: gates flag" "$out";; esac
git fetch -q origin main; base=$(git rev-parse origin/main)
lane laneDir2 c/c.go 'package c
func C() int { return 92 }'; lanesha=$(git rev-parse laneDir2); git checkout -q --detach "$base"
FAKE_LANE_RUN="in_progress " FAKE_INPROG=2 act laneDir2
expect "direct: a lane run in progress is waited for" 0 $rc
expect "direct: main is the lane's own sha after the wait" "$lanesha" "$(git --git-dir="$O" rev-parse main)"
git fetch -q origin main; base=$(git rev-parse origin/main)
lane laneDir3 c/c.go 'package c
func C() int { return 93 }'; lanesha=$(git rev-parse laneDir3); git checkout -q --detach "$base"
FAKE_LANE_RUN="completed failure" act laneDir3
expect "direct: a failed lane run means a candidate (which here is green)" 0 $rc
case "$out" in *"pushing candidate land-verify/"*) ok "direct: a failed lane run is not reused";; *) bad "failed lane run" "$out";; esac
git fetch -q origin main; base=$(git rev-parse origin/main)
lane laneDir4 c/c.go 'package c
func C() int { return 94 }'; lanesha=$(git rev-parse laneDir4); git checkout -q --detach "$base"
act laneDir4
case "$out" in *"pushing candidate land-verify/"*) ok "direct: no lane run means a candidate";; *) bad "no lane run" "$out";; esac
# a lane not on top of main is cherry-picked (a new sha) and goes through a candidate, whatever its own run says
git checkout -q -B laneOld "$base~1" 2>/dev/null; mkdir -p c; printf 'package c\nvar Old = 1\n' >c/old.go; G add -A; G commit -q -m "lane laneOld"; oldsha=$(git rev-parse laneOld); git checkout -q --detach "$base"
FAKE_LANE_RUN="completed success" act laneOld
expect "direct: a lane behind main lands through a candidate" 0 $rc
case "$out" in *"gates (true)"*) ok "a cherry-picked train runs every gate";; *) bad "a cherry-picked train must not narrow the gates" "$out";; esac
case "$out" in *"landing its"*"unchanged"*) bad "a lane behind main was landed unchanged" "$out";; *) ok "direct: a lane behind main is not landed unchanged";; esac
# two lanes are a train: no shortcut
git fetch -q origin main
lane laneT1 c/t1.go 'package c
var T1 = 1'
lane laneT2 c/t2.go 'package c
var T2 = 1'
git checkout -q --detach "$base"
FAKE_LANE_RUN="completed success" act --no-push laneT1 laneT2
case "$out" in *"unchanged"*) bad "a two-lane train took the shortcut" "$out";; *) ok "direct: two lanes are never the shortcut";; esac


# The real chain: land-queue stages, then runs land from its stage, which stages again (scripts/land-stage.sh).
# A landing through the queue on Actions verify lands; a landed tree with another required-jobs table is refused;
# a stage without the files the verify judges by is refused at the start, by name.
echo "queue -> land staging chain"
QCHAIN() { ( cd "$W" && LAND_QUEUE_GREEN="bash $T/green.sh" LAND_QUEUE_LOGS=$T/qlogs-chain "$@" 2>&1 ); }
printf '%s\n' '#!/usr/bin/env bash' 'exit 0' >"$T/green.sh"
git fetch -q origin main; base=$(git rev-parse origin/main)
lane laneChain1 c/chain1.go 'package c
var Chain1 = 1'; git checkout -q --detach "$base"; cur=$(git --git-dir="$O" rev-parse main)
rm -f "$T/gh.calls"
out=$(QCHAIN bash "$here/land-queue" --verify actions --tree "$W" laneChain1); rc=$?
expect "chain: land-queue -> land with Actions verify lands" 0 $rc
case "$(cat "$T"/qlogs-chain/attempt-*.log 2>/dev/null)" in *"succeeded, required jobs ran"*) ok "chain: the required jobs were checked from the staged files";; *) bad "chain required jobs" "$(cat "$T"/qlogs-chain/attempt-*.log 2>/dev/null | tail -20)";; esac
case "$out" in *"different .github/ci-required-jobs"*|*"lacks"*) bad "chain: a staged-file refusal on identical tables" "$out";; *) ok "chain: no staged-file refusal";; esac
expect "chain: main moved by the lane's commit" 1 "$(git --git-dir="$O" rev-list --count "$cur..main")"
git fetch -q origin main; base=$(git rev-parse origin/main)
lane laneChain2 .github/ci-required-jobs 'always	exact	1	Plan CI Lanes'; git checkout -q --detach "$base"; cur=$(git --git-dir="$O" rev-parse main)
rm -f "$T/gh.calls"
out=$(QCHAIN bash "$here/land-queue" --verify actions --tree "$W" laneChain2); rc=$?
expect "chain: a landed tree with another table is refused through the queue" 1 $rc
case "$out" in *"reason=actions"*) ok "chain: the queue names the actions refusal";; *) bad "chain refusal" "$out";; esac
expect "chain: nothing pushed" "$cur" "$(git --git-dir="$O" rev-parse main)"
expect "chain: the table is compared before any candidate is pushed or any run is waited for" "" "$(cat "$T/gh.calls" 2>/dev/null)"
expect "chain: no candidate branch" "" "$(cand_branches)"
# a stage missing what the verify judges by: refused at the start, naming the file, nothing pushed, gh never asked
R3=$T/r3; rm -rf "$R3"; mkdir -p "$R3/.github"; cp -R "$here" "$R3/scripts"; cp -R "$here/../.github/scripts" "$R3/.github/scripts"; cp "$here/../.github/ci-required-jobs" "$R3/.github/ci-required-jobs"
git fetch -q origin main; base=$(git rev-parse origin/main)
lane laneChain3 c/chain3.go 'package c
var Chain3 = 1'; git checkout -q --detach "$base"; cur=$(git --git-dir="$O" rev-parse main)
for gone in scripts/ci-required-jobs .github/ci-required-jobs .github/scripts/ci-impact-classify .github/scripts/ci-docs-like-paths; do
  cp -R "$R3" "$T/r3x"; rm -f "$T/r3x/$gone"; rm -f "$T/gh.calls"
  out=$(cd "$W" && "$T/r3x/scripts/land" --verify actions laneChain3 2>&1); rc=$?
  expect "stage missing $gone: refused at the start" 1 $rc
  want=$(basename "$gone"); [ "$want" = ci-required-jobs ] && [ "${gone#.github}" != "$gone" ] && want=ci-required-jobs.tsv; [ "${gone#.github/scripts/}" != "$gone" ] && want=ci/$(basename "$gone")
  case "$out" in *"lacks"*"$want"*) ok "stage missing $gone: the message names $want";; *) bad "stage message for $gone (want $want)" "$out";; esac
  case "$out" in *"different"*) bad "a missing file was reported as different" "$out";; *) ok "stage missing $gone: not reported as different";; esac
  expect "stage missing $gone: gh never asked, nothing pushed" "$cur" "$(git --git-dir="$O" rev-parse main)$(cat "$T/gh.calls" 2>/dev/null)"
  out=$(QCHAIN bash "$T/r3x/scripts/land-queue" --verify actions --tree "$W" laneChain3); rc=$?
  case "$out" in *"reason=stage"*) ok "stage missing $gone: through the queue too";; *) bad "queue stage refusal for $gone" "$out";; esac
  rm -rf "$T/r3x"
done
# the layout is decided once: a flat stage (it holds .stage-owner) never reads its parent, a checkout never reads scripts/ci
FS=$T/flatstage; rm -rf "$FS" "$T/.github"; mkdir -p "$FS/ci" "$T/.github/scripts"
cp "$R3/scripts/land" "$R3/scripts/land-stage.sh" "$R3/scripts/ci-required-jobs" "$FS/"; cp "$R3/.github/ci-required-jobs" "$FS/ci-required-jobs.tsv"; cp "$R3/.github/scripts/ci-docs-like-paths" "$FS/ci/"
echo $$ >"$FS/.stage-owner"
cp "$R3/.github/scripts/ci-impact-classify" "$T/.github/scripts/ci-impact-classify"      # planted in the stage's parent
out=$(cd "$W" && LAND_STAGE_DIR= "$FS/land" --verify actions laneChain3 2>&1); rc=$?
expect "layout: a flat stage missing the classifier is refused although its parent holds one" 1 $rc
case "$out" in *"lacks"*"ci/ci-impact-classify"*) ok "layout: the stage message names the classifier";; *) bad "flat stage planted parent" "$out";; esac
rm -rf "$T/.github"
CK=$T/ck; rm -rf "$CK"; cp -R "$R3" "$CK"; mkdir -p "$CK/scripts/ci"; printf '#!/bin/sh\necho STRAY\n' >"$CK/scripts/ci/ci-impact-classify"
SD=$T/ckstage; rm -rf "$SD"; mkdir -p "$SD"; echo $$ >"$SD/.stage-owner"
( . "$CK/scripts/land-stage.sh"; land_stage_copy "$CK/scripts" "$SD" )
expect "layout: a checkout's classifier comes from .github, not from a stray scripts/ci" "$(cat "$R3/.github/scripts/ci-impact-classify")" "$(cat "$SD/ci/ci-impact-classify")"
SD2=$T/ckstage2; rm -rf "$SD2"; mkdir -p "$SD2"; echo $$ >"$SD2/.stage-owner"; mkdir -p "$SD/../.github"
( . "$CK/scripts/land-stage.sh"; land_stage_copy "$SD" "$SD2" )
expect "layout: a flat stage is staged again from its own flat names" "$(cat "$R3/.github/scripts/ci-impact-classify")" "$(cat "$SD2/ci/ci-impact-classify")"
rm -rf "$CK" "$SD" "$SD2" "$FS"
# the flat-stage layout works from a repository layout that is staged twice (the chain above) and fallbacks stay explicit
out=$(cd "$W" && "$R3/scripts/land" --verify local --dry-run laneChain3 2>&1); rc=$?
expect "a stage lacking the CI files does not matter for --verify local" 0 $rc

unset LAND_ACTIONS_GH LAND_ACTIONS_APPEAR LAND_ACTIONS_WAIT

# land-queue passes --verify (both spellings) to land: an unknown value is refused by land
out=$(cd "$W" && bash "$here/land-queue" --local --verify=bogus --tree "$W" laneAxU 2>&1); rc=$?
case "$out" in *"unknown flag"*) bad "queue --verify=" "$out";; *"reason=usage"*) ok "queue passes --verify=value through";; *) bad "queue --verify=" "$out";; esac
out=$(cd "$W" && bash "$here/land-queue" --verify bogus --tree "$W" laneAxU 2>&1); rc=$?
case "$out" in *"unknown flag"*) bad "queue --verify" "$out";; *"reason=usage"*) ok "queue passes --verify value through";; *) bad "queue --verify" "$out";; esac

# guards
out=$(cd "$M" && "$LAND" --dry-run laneA 2>&1); rc=$?
expect "primary checkout refused" 1 $rc
echo dirty >"$W/untracked.txt"
out=$(land --dry-run laneC); expect "dirty tree refused" 1 $?
rm -f "$W/untracked.txt"

# timings: every landing above wrote one line; none to the real log
expect "timings: a landed line per push" "yes" "$(awk -F'\t' '$1=="land" && $3=="landed"{n++} END{print (n>=3)?"yes":"no"}' "$T/timings.tsv")"
expect "timings: a failed line names its step" "yes" "$(awk -F'\t' '$1=="land" && $3=="failed" && $4!=""{n++} END{print (n>=1)?"yes":"no"}' "$T/timings.tsv")"
expect "timings: no dry-run or print-runner line" "0" "$(awk -F'\t' '$3=="dry-run"{n++} END{print n+0}' "$T/timings.tsv")"
expect "timings: every line has 8 columns" "0" "$(awk -F'\t' 'NF!=8{n++} END{print n+0}' "$T/timings.tsv")"

echo
echo "selftest: $pass passed, $failn failed"
[ "$failn" = 0 ]
