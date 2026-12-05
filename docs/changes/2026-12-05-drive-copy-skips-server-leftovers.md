---
date: 2026-12-05
title: the drive copy skips the backup server's leftover upload files
class: yellow
---
What: the listing in `scripts/drive-backup-sync` no longer includes `*.rest-server-temp*` (what restic's rest-server leaves when an upload is cut off), on the source and on the drive.
Why: one zero-byte leftover from a refused upload on 2026-12-03 was copied, failed the name-equals-hash check, and made nine runs over two days report `failed` and mail the owner, while every real file had been copied and verified ([problem record](../problems/drive-copy-failed-on-a-backup-server-leftover-2026-12-05.md)).
Proof: selftest case S15 failed before the change and passes after (93 of 93). Installed on the Mac; the real run of 2026-12-05 06:28 UTC reported `result=ok`, 3,130 files and 206,715,119,476 bytes equal to Node A, and Node B's status file says ok. Not proved: the recovery mail arriving.
Replaced: a listing that took every non-lock, non-dot file for a repository file.
Undo: revert this commit and re-run `scripts/install-drive-backup-sync`.
