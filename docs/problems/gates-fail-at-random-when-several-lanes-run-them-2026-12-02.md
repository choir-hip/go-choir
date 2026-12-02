# The local gates fail at random when several lanes run them at once

Standing: governing | kind: happened | settled-by: three scripts/land-queue logs for lane deploy-env on 2026-12-02 and a builder's report from lane drive-backup-sync the same hour

**Problem.** On 2026-12-02, with seven builders working on the Mac, the
landing of lane deploy-env was set aside at `gates` three times. Each time
different checks were marked FAIL (check-native-stores,
check-shared-code-tests --selftest, test-node-b-log-age,
selftest-owner-files-writes, check-store-handles) while their own output
ended in a pass line, and each passes when run alone in the same tree. A
builder in another lane saw the same shape the same hour
(selftest-store-schema-floor printed PASS and was marked FAIL).

**Evidence.** The three attempt logs; the fourth attempt, run with
`GATES_JOBS=3`, passed with no change to the tree.

**Belief (not established).** Checks in different lanes share something:
a fixed temporary path, a lock, or a port. The runner already tags some
checks `serial` for this reason inside one run; nothing covers two runs.
Load alone is less likely, since the checks fail quickly, not by stalling.

**Remaining error.** The cause is not found. Until it is, a landing may
need a retry while builders run gates, and a retry proves nothing about the
change. Each concurrent development session makes it likelier.
