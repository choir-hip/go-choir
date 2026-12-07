---
date: 2026-12-06
title: a test PostgreSQL server cannot outlive its test process
class: yellow
---
What: internal/dbx/dbxtest runs the throwaway server under a supervising shell that stops it and removes its directory when the test process is gone (SIGKILL, timeout, panic included); each cluster directory carries an owner marker, and a sweeper at helper start stops and removes marked clusters whose owner is dead, leaving foreign servers and live owners alone; a database test that cannot get a server now fails with the cause instead of skipping.
Why: leaked servers each held a SysV shared-memory segment; at 32 the Mac could start no more and database suites skipped silently (docs/problems/interrupted-go-tests-leave-postgresql-servers-that-exhaust-shared-memory-2026-12-06.md).
Proof: internal/dbx/dbxtest tests (kill with SIGKILL, kill by -timeout, sweeper identification, missing initdb); see the report for the package runs and gates. Not proved over a week.
Replaced: pg_ctl start with cleanup only in dbxtest.Main; t.Skipf on a failed start.
Undo: revert; leaked servers return.
