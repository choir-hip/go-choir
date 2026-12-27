---
date: 2026-12-27
title: Run-events reader on verified archive history and legacy duplicate migration
class: orange
---
What: Added `internal/historyread` to serve the first historical reader, `GET /api/runs/{id}/events`, from the guest catalog and sealed tape. It preserves legacy after/limit/next_after pagination and seq/stream_seq ordering, re-verifies every returned record and receipt on the guest, decrypts the private projection batch with the guest key, and matches `Store.ListEventsAfter` on a production-schema store with events split across `og_objects` and `choir_events` plus a duplicate legacy row. `PlanRunEventMigration` deduplicates deterministically (`og_objects` wins), counts duplicates by source, refuses conflicting bodies or ordinals, requires complete tape bindings and never edits store rows. The run-events API handler takes an optional dependency-injected archive reader: covered pages come from tape, incomplete coverage falls back to the hot store, and unavailable/corrupt archive data returns HTTP 500 instead of an empty page.
Why: Moving the first reader unblocks eventual hot-store retirement; incomplete coverage and tape failures must be visible refusals, not silent empty results, and duplicate legacy rows must migrate once without loss.
Proof: Local `go test ./internal/historyread` passes production-schema pagination parity, duplicate migration and conflict refusal, guest re-verification, wrong-key/mutated-record refusal, incomplete/unavailable/absent distinction; targeted `GOTOOLCHAIN=go1.26.10 go test ./internal/agentcore -run TestRunEventsRoute` passes the dependency path, fallback and 500 refusal. No production process installs a reader and nothing was deployed or proved live.
Replaced: The run-events route still defaults to the existing hot-store reader when no archive reader is installed; no runtime data was changed.
Undo: Revert the commit; packages and optional hook are additive and unwired in production.

The catalog now rejects an uncovered tail and excludes later ordinals
before computing page continuation. The route forwards the archive
reader's cursor even at the 1000-row maximum. Local Go 1.26.10 catalog,
historyread and TestRunEventsRoute checks passed after reproducing the
prefix, missing-tail and cursor failures. No live activation.
