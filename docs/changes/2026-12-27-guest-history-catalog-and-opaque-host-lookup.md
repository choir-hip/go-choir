---
date: 2026-12-27
title: Guest-owned history catalog and opaque host tape lookup
class: orange
---
What: Added `internal/historycatalog` (guest SQLite catalog keyed by logical identity, op ordinal, logical/stream sequence, contiguous verified coverage and both pin receipt digests, storing only opaque host handles) and `internal/historyarchive` (disposable host index mapping opaque handle to locator, reading sealed tape event, encrypted payload and both pin receipts through `tapestore`, and verifying digests and signed receipts without decrypting private payloads). Lookup accepts only an opaque handle and computer id; lost guest catalogs rebuild only into a new file from verified signed records, and lost host indexes rebuild deterministically to the same handles.
Why: The redesign's keystone is an authorized history read path that does not depend on the hot store: history identity must not be a host path or offset, the guest verifies receipts itself, and private payload decryption stays on the guest.
Proof: Local `go test ./internal/historycatalog ./internal/historyarchive` passes tests for verified-receipt-only writes, contiguous coverage and gaps, forbidden owner/computer/capability, opaque-handle vocabulary, bad signatures, missing/cold/unavailable/corrupt tape, and lost-guest-catalog/lost-host-index rebuild. Not deployed or activated; no live Paper data read.
Replaced: Nothing runtime; additive packages. No generic deletion, host private authority or production activation.
Undo: Revert the commit; packages are additive and unwired.
