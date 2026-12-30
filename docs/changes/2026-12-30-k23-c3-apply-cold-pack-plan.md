---
date: 2026-12-30
title: K23 C3 lets the host apply a cold pack retirement plan
class: red
---
What: The host can submit a cold pack retirement plan to the running guest.

Why: Archived objects still occupy hot storage until the guest retires them.

Replaced: C2 stopped at a verified plan and a store method. The operator
now has a command to connect them. No automatic selection or schedule was added.

Run `choir-cold-tier apply-guest-pack-plan --computer <id> --kind <kind>
--pack <sha256> --guest-url http://<guest-ip>:8085 --dry-run` to verify the
S3 pair and count candidates. Omit `--dry-run` to apply. Alternatively use
`--plan <file>` with trusted output from `guest-packs-plan`. File mode checks
manifest and ordered ID consistency locally. It cannot authenticate an edited
file or establish that S3 still holds the archive. Protect the file and retain
both archive objects.

The host posts directly to `/internal/runtime/storage/retire-cold-pack`
without credentials, proxies or redirects. The guest checks the host peer,
computer and every batch before appending. Epoch 138 covers the new guest
route. The tape, comparison rules and replay format are unchanged. A failed
request may have committed a prefix. Retry the same verified plan. Stale
and absent rows count as candidates, so use reclaimed pages and independent
disk measurements to assess savings.

Proof: Local tests cover forged callers, strict decoding, fake S3 and file dry
runs, 513 candidates in two requests, and tape-backed deletion with warm
cache invalidation and changed-version survival. Staging and the 10–20 GB
Paper target remain unproved.

Undo: Stop submissions and revert the bridge while keeping the security
epoch monotone and C2 replay support intact. Code rollback cannot restore
rows. Use the retained archive and offline rehydration for recovery.
