---
date: 2026-12-21
title: corpusd sequential background backfill for missing published Autopaper images
class: orange
---
What: Added a bounded, sequential background backfill in `internal/platform/image_corpus.go` started by `StartImageCorpus` when an image gateway is configured. Each sweep checks up to 60 of the newest published Autopaper stories on the public front window, finds current versions whose `publication_version` image attachment is missing or `failed`, and processes them one at a time through the existing carryover/vector-reuse/`ensureImage` path (paid `gpt-6-luna` generation only when no corpus match exists). Failed rows from earlier attempts are retried; non-provider failures get an in-memory cooldown, and provider/gateway refusals back off exponentially from 30s to 15m, resetting on success. A clean sweep rests 5 minutes and wakes on context cancellation. `cmd/corpusd/main.go` now sets the embedder before `StartImageCorpus` so the first sweep's corpus lookup sees it.
Why: Published Autopaper stories from before the image pool wiring (13 live front-page stories before `7a8b55388`) had no ready artwork because publish-time queueing only ran for new publishes, leaving missing or failed `image_attachments` rows.
Proof: Local `GOTOOLCHAIN=go1.26.10 GOFLAGS=-mod=readonly go test -count=1 -race -timeout 25m ./internal/platform/...` passes under the nix dev shell's pgvector PostgreSQL 17 (`ok ... 965.940s`; the package's 1263 tests exceed Go's default 10m timeout under `-race`, so the exact command without `-timeout` times out). `scripts/check-entries`, `scripts/check-doc-standing --base origin/main`, and `scripts/check-guest-security-epoch --base origin/main` pass; deployed staging proof not run (no push).
Replaced: Manual one-off backfill of pre-`7a8b55388` published story artwork; publish-time `queuePublicationImage` remains the path for new publishes.
Undo: `git revert` the landing commit; no schema or stored-data migration.
