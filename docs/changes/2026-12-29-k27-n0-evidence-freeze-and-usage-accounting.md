---
date: 2026-12-29
title: Reproducible offline K27 N0 evidence freeze, blind isolation, and usage accounting
class: yellow
---
What: Add offline package `internal/newsroomfreeze` and CLI `cmd/choir-k27-freeze` implementing K27 N0 evidence freezing, isolated per-cutoff desk evidence projection, model-driven beat/front decision auditing, blind labeling isolation with pre-unblinding dispute resolution, full multi-stage usage/failure/backlog accounting over comparable `internal/llmcost` authorized rates, and a structured inventory of concrete missing production telemetry sources.

Why: K27 N0 requires freezing a consecutive seven-day intake window with ordered arrivals, availability times, original cutoffs, hashed manifests, blind labels, and complete cost/failed-work coverage before either arm sees the holdout, without any synthetic editorial scorer or importance formula and without mixing offline N0 tooling into K23 storage recovery packages or production adapters.

Proof: Uncached race tests passed locally for `internal/newsroomfreeze` and `cmd/choir-k27-freeze` (`GOFLAGS=-mod=mod go test -count=1 -race ./internal/newsroomfreeze ./cmd/choir-k27-freeze`), covering seven-day holdout freeze/certification, refusal of development fixtures as holdout, strict `PublishedAt` non-substitution, malformed timestamp and private/unverified evidence refusal, original-clock and scope-bound hashing without exposing content in manifests, future-invariance across cutoffs, model-driven beat/front decision and usage linkage audits, salt-invariant blind labeling isolation and dispute gating, shared-work once-only deduplication, zero-publication day overhead/failed-work accounting, and refusal of missing production telemetry sources. Repo gates `scripts/check-desk-names`, `scripts/check-entries`, `scripts/check-doc-standing`, and `scripts/check-commit-trailers` passed locally. Real seven-day production N0 freeze remains unproved until production telemetry gaps N0-1..N0-7 are closed (see `docs/problems/k27-n0-evidence-freeze-and-production-usage-sources-2026-12-29.md`); calibration claim `20261229T1410Z-k27-n0-evidence-freeze-review-and-ci` remains open for independent review and lane CI.

Replaced: Ad-hoc development-only evidence-cut scripting without seven-day manifest certification, blind labeling isolation, or full cost/failed-work usage accounting. Existing `internal/newsroom`, `cmd/choir-newsroom-replay`, K23 storage packages, and production runtime adapters remain untouched.

Undo: Revert this commit to remove `internal/newsroomfreeze`, `cmd/choir-k27-freeze`, and their problem, claim, and change records.
