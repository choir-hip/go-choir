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

The fixture starts the server detached (it is reparented at once), and
cleanup runs only when the test function returns. A `go test` timeout, a
killed builder or a closed terminal skips the cleanup. Not confirmed by
reading the fixture.

## Remaining error

The fixture's code has not been read, so the fix is not chosen: a server
that exits when its parent's pipe closes, a sweeper at fixture start that
stops servers whose test directory's owner process is gone, or a shared
server per `go test` run. Until then the limit will be reached again, and a
skipped database suite must be read as a failure.
