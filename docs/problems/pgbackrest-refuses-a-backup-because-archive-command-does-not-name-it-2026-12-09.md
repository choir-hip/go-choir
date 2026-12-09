# pgBackRest refuses the first full backup: the archive command does not name it (2026-12-09)

Standing: governing | kind: happened | settled-by: the first full backup on home ending green after this fix deploys (go-choir-pgbackrest-backup.service Result=success and pgbackrest info showing one full)

## Problem

After P1 deployed (8754cc096, 2026-12-09 about 15:20Z), the lead started the first full backup on home: `systemctl start go-choir-pgbackrest-backup.service`. It failed at once:

    ERROR: [068]: archive_command '/nix/store/...-choir-archive-push %p' must contain pgbackrest

So home has no backup in the repository. The replication check stays red with "no backup exists in the repository", which is correct.

## Evidence

- pgBackRest 2.58.0, `src/command/check/common.c:22-38` (`checkArchiveCommand`). It throws `ArchiveCommandInvalidError` when `archive_command` does not contain `PROJECT_BIN` (`"pgbackrest"`, `src/version.h:15`).
- It is called from `checkDbConfig` (`:88`) on a primary when `archive-check` is valid and set; `archive-check` defaults to on. `checkDbConfig` is called by backup (`src/command/backup/backup.c:1089`).
- Our `archive_command` is a wrapper, `nix/choir-site-pg-replication.nix:64`, `writeShellScript "choir-archive-push"`. The wrapper calls pgBackRest's archive-push, keeps a segment on failure and latches a gap at 1024 waiting segments. Its store name does not contain "pgbackrest".
- Archiving itself works: `pg_stat_archiver` showed 144 archived and 0 failed. Only the backup's configuration check refuses.

## Belief

Neither review seat nor the evaluation test read the backup's configuration check, so nothing caught this before the deploy. The test checked that the command ended in `-choir-archive-push %p`. It did not check what pgBackRest demands of the command.

The fix names the wrapper `choir-pgbackrest-archive-push`, so its store path contains "pgbackrest", and `scripts/test-pg-replication-eval.py` E1 now asserts that. `archive-check` stays on: it is also what makes a backup wait for the WAL it needs. Changing `archive_command` needs only a reload, not a restart.

## Remaining error

- Unproved until it is deployed: that the backup then passes every other check, the S3 upload and encryption included.
- Other pgBackRest commands may hold similar checks on the configuration. The stanza unit already passed; the restore drill and the standby seed have not run.
