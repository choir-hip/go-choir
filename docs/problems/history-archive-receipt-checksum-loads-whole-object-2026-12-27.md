# History archive archived-receipt checksum loads the whole object (2026-12-27)

Status: open; recorded before changing `internal/platform/history_archive.go`.
Evidence is the working-branch code at `9d479fab6b`; no live data was read.

## Problem

`platform.Service.fetchArchivedAppendReceipt` recovers a locator from an
append receipt that has been cold-archived to S3. After `s3cold.Client.Fetch`
downloads the archive object into a temporary file, the code does:

```go
raw, err := os.ReadFile(local)
...
sum := sha256.Sum256(raw)
if hex.EncodeToString(sum[:]) != span.sha256 { ... }
count, err := scanReceiptArchiveObject(local, archive, ...)
```

It reads the entire archive object into one heap allocation just to recompute
the SHA-256 that `Fetch` already streamed over the network, then reopens and
streams the same file again through `scanReceiptArchiveObject` (gzip JSONL).
An archive object can hold up to the configured receipt chunk (default 50,000
rows), so this is a full-object allocation on every archived locator recovery,
and the scan/checksum also does not observe `ctx` cancellation: a canceled
lookup can continue hashing and decoding after its deadline.

## Evidence

- `internal/platform/history_archive.go`: `fetchArchivedAppendReceipt` uses
  `os.ReadFile(local)` then `sha256.Sum256(raw)`, and calls
  `scanReceiptArchiveObject(local, ...)` without a context.
- `internal/s3cold/client.go`: `getOnce` already streams the HTTP body through
  `io.MultiWriter(tmp, hasher)` and validates `expectedSHA256`; the second
  full-object read in `history_archive.go` is redundant and unbounded in heap
  for the archive object size.
- `internal/platform/receipt_archive.go`: `scanReceiptArchiveObject` decodes
  gzip JSONL without checking a context.
- Existing tests (`internal/platform/history_archive_recovery_test.go`) cover
  corruption, missing objects and tampered receipts, but not cancellation
  (before, during checksum streaming, or mid-scan) and not that checksum
  validation streams exact bytes without an `os.ReadFile` allocation.

## Belief

The archived receipt checksum can be computed by streaming the local file in
fixed-size chunks through SHA-256 while checking the context, validating the
exact expected size (including rejecting extra bytes) and the recorded digest,
and the gzip JSONL scanner can accept a context checked per row/decode step.
Errors must stay distinct: cancellation returns the context error, a size or
digest mismatch is `historyarchive.ErrCorrupt`, and an unreadable file is
`historyarchive.ErrUnavailable`. No rehydration, hot-row write, or fallback to
unverified data is added.

## Remaining error

- The object is still fetched to a temporary file and scanned once for gzip
  rows after hashing; this change removes the full-object memory allocation and
  adds cancellation, not the temp-file double read. A streaming-temp-file
  checksum is the bounded fix for the identified allocation; the existing
  scanner remains the single row verifier.
- Live S3 and a real large archive object are not exercised here; tests use the
  existing isolated fake S3 fixture and direct stream/scanner cancellation.

## Integration follow-up — history read classification

The integrated store suite found five unclassified hot fallback reads.
The move to history methods also left stale inventory keys. The detector
now follows the names of the history entry points as well as the direct
store calls, retaining relaxed polling at its callers and consistent
evidence reads. TestListEventsCallSitesAreClassified failed before this
update and passed afterwards. This static inventory does not prove that
every context forwarded at runtime has the intended consistency.
