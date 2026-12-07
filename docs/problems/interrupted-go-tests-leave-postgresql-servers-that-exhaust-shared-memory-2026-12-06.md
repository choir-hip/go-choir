# Interrupted Go tests leave PostgreSQL servers running until the Mac has no shared memory left (2026-12-06)

Standing: governing | kind: happened | settled-by: a test fixture whose server cannot outlive its test process, and a week with no orphaned test server on the Mac

## Problem

A test that needs PostgreSQL starts its own server in a temporary directory.
When the test process is killed or times out, the server stays. The Mac
allows 32 System V shared-memory segments; each server holds one. At 32, no
new server starts, and the suites that need one skip. A skip reads as a
pass unless the reader counts skips.

## Evidence

- 2026-12-06, about 13:00 UTC: a builder's database suites skipped. `ipcs -m`
  showed 32 segments. 32 PostgreSQL servers had no parent process: 23 in
  per-test temporary directories, 1 h 40 min to 19 h 44 min old, and 9 in
  dev-shell temporary directories, two to three and a half days old. Each
  had five child processes, the idle background set, so none had a client.
- The lead sent each of the 31 older than an hour a smart shutdown (SIGTERM,
  which completes only with no client connected), by process id. All 31
  exited; segments in use fell from 32 to 2. The builder's suites then ran
  with no skip.
- Which sessions started them is not known. The operating contract says to
  kill only one's own processes; these could not be shown to be the lead's,
  and the act is reported to the owner for that reason.

## Belief

Confirmed by reading `internal/dbx/dbxtest` (2026-12-06). The fixture started
the server with `pg_ctl start`, which daemonizes it at once, and stopped it
only in `dbxtest.Main`, after `m.Run()` returns. Three ways around that: a
SIGKILL, a `-timeout` panic or a closed terminal never reaches the stop;
`cmd/vmctl` runs database tests with no `TestMain` that calls `Main`, so it
leaked on every run; and a start that failed for lack of shared memory made
the tests `t.Skipf`, which read as a pass.

## Fix (yellow, internal/dbx/dbxtest)

- The server runs in the foreground of a supervising shell in its own session
  (no `pg_ctl`). The shell polls the test process by pid and start time every
  second and, when it is gone, stops the server (fast shutdown, then kill) and
  removes the directory. It works on macOS and Linux; it does not use
  PR_SET_PDEATHSIG.
- Each cluster directory holds a marker (owner pid and start time). Before a
  test binary starts a cluster, a sweeper stops and removes marked clusters
  whose owner is gone, only when the pid in `postmaster.pid` is a postgres on
  that very data directory. A foreign postgres, an unmarked directory and a
  live owner are left alone.
- A database test that cannot get a server now fails, naming the cause ("no
  SysV shared memory segment free: N test clusters running" when the log says
  so).
- Tests: a helper test binary killed with SIGKILL and one ended by a `-timeout`
  expiry each leave no postgres and no directory; the sweeper's identification
  rule; a missing `initdb` fails.
- Not done: one shared cluster per `go test` invocation. Each package still
  starts its own; the watchdog makes that safe, and it is a larger change.

## Remaining error

Servers leaked before this change (including dev-shell ones) are not marked
and are never swept; they need a hand stop by pid. A watchdog shell killed
with SIGKILL together with its owner leaves the server until the next test
run's sweeper. Not yet proved over a week with no orphan.
