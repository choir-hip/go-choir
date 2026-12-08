# Sourced by scripts/land and scripts/land-queue (not run on its own). The one rule for what a staged copy holds.
#
# Both scripts run from a copy in a temporary directory, because checking out other commits replaces the files
# in the tree. A "flat stage" holds, side by side:
#   land land-queue gates check-app-compiles check-shared-code-tests land-timing.sh land-stage.sh
#   lane-run-green          the one decision "is the lane's own run green", used by scripts/land and by scripts/gates
#   gh-run-for-sha          the one way a run is found by head sha (the unfiltered run list), used by lane-run-green, land and land-queue
#   gates-self-certifying.txt  the paths whose change forbids narrowing the gates (read from the stage, never from the landed tree)
#   ci-required-jobs        the program that decides whether a CI run ran the jobs a change requires
#   ci-required-jobs.tsv    its table (.github/ci-required-jobs in the repository)
#   ci/ci-impact-classify   the plan job's classifier, and ci/ci-docs-like-paths which it sources
# A repository checkout holds the same files as scripts/<name>, .github/ci-required-jobs and
# .github/scripts/<name>. land_stage_copy <from> <to> decides the layout of <from> ONCE: it is a flat stage if and
# only if it holds `.stage-owner` (the marker both scripts write into the directories they make), and then only the
# flat names are copied and `..` is never looked at (a stage lives in the temporary directory, whose parent anyone on
# the machine can write); otherwise it is a checkout and only scripts/ and ../.github/ are read. There is no per-file
# fallback from one layout to the other. A stage can so be staged again: land-queue stages from the checkout and runs
# land from its stage, and land stages from there. Nothing is invented and nothing is fatal here; the files a verify
# needs are checked by the script that needs them, at its start (scripts/land, land_need_ci_files).
land_stage_copy() { # <from-dir> <to-dir>
  local s=$1 d=$2 f
  for f in gates check-app-compiles check-shared-code-tests land-timing.sh land-stage.sh ci-required-jobs lane-run-green gh-run-for-sha gates-self-certifying.txt; do
    cp "$s/$f" "$d/$f" 2>/dev/null || true
  done
  mkdir -p "$d/ci" 2>/dev/null || true
  if [ -f "$s/.stage-owner" ]; then
    cp "$s/ci-required-jobs.tsv" "$d/ci-required-jobs.tsv" 2>/dev/null || true
    for f in ci-impact-classify ci-docs-like-paths; do cp "$s/ci/$f" "$d/ci/$f" 2>/dev/null || true; done
  else
    cp "$s/../.github/ci-required-jobs" "$d/ci-required-jobs.tsv" 2>/dev/null || true
    for f in ci-impact-classify ci-docs-like-paths; do cp "$s/../.github/scripts/$f" "$d/ci/$f" 2>/dev/null || true; done
  fi
}
