# The drive copy failed for two days on one leftover upload file (2026-12-05)

Standing: governing | kind: happened | settled-by: the drive copy reporting ok with the leftover still on Node A (seen 2026-12-05 06:28 UTC)
## Problem

Every run of `scripts/drive-backup-sync` from 2026-12-03 04:19 UTC to
2026-12-05 04:53 UTC (nine runs) ended `result=failed`: "1 copied file(s)
cannot be read or do not match their content hash". The owner got the mail
"failed an integrity or safety check". `last_good_epoch` stopped at
2026-12-02 22:19 UTC, so the 36 hour age alert was also due.

## Evidence

- The file named every time was one path in `nodeb/daily/data/c7/`, ending
  `.rest-server-temp1383160730366216083`, zero bytes, written on Node A at
  2026-12-03 02:51 UTC.
- Node B's backup of 2026-12-03 02:46 UTC failed at 02:51:44 with
  `Save(<data/c798f4c96a>) failed: unexpected HTTP response (507): 507
  Insufficient Storage`. The backup server leaves `NAME.rest-server-tempNNN`
  when an upload is cut off. The retry at 03:00 succeeded (snapshot
  `84f3e304`), and so did the backups of 12-04 and 12-05.
- The sync script listed every file under `nodeb` except locks and dot files,
  so it copied the leftover, hashed it, found the name is not the hash, moved
  it to `backup-repository-bad/<run>/`, and failed; the next run copied it
  again.
- Every real repository file was copied and verified in those runs: 243, 207
  and 215 files on the three days with new backups. The drive copy was never
  short of data; only the verdict was wrong.

## Belief

The copy was sound and the verdict was a false alarm caused by the listing
taking the backup server's temporary file for a repository file. The 507 is
the known stale size counter of the append-only server after a prune (the
other server process deletes; this one never subtracts), not a full disk: the
repository was 179 GiB against a 427 GiB limit.

## Fix

The listing skips `*.rest-server-temp*` on both sides
(`scripts/drive-backup-sync`, selftest case S15, written first and seen
failing). Installed on the Mac on 2026-12-05; the run at 06:28 UTC reported
`result=ok`, 3,130 files and 206,715,119,476 bytes equal to Node A.

## Remaining error

- The leftover file is still on Node A (zero bytes). The append-only server
  cannot delete it; the weekly prune window may. It is harmless.
- The stale size counter is not fixed on the host: the restart of the
  append-only server after each prune is written in Node A's private config
  and not yet applied. Until it is, a 507 can recur roughly two weeks after a
  server start (the counter grows about 14 GiB a day toward 427 GiB).
- The mail's "integrity or safety check" wording was right for the script's
  verdict and wrong for the fact. No change made to the wording.
- `backup-repository-bad/` on the drive holds nine zero-byte copies of the
  leftover; nothing expires that folder.
