---
date: 2026-12-30
title: Check frozen capture availability against host observations
class: red
---
What: The offline command checks one public owner and computer against a
verified seven-day intake. It prints the manifest digest, the digest of
the supplied page bytes, checked owner and computer digests, and counts of unique captures and deliveries.
On refusal it emits a generic diagnostic and no report.

```sh
go run ./cmd/choir-k27-freeze verify-readiness \
  --intake "$CANONICAL_INTAKE" --manifest "$MANIFEST" \
  --owner "$EXPECTED_OWNER" --computer "$EXPECTED_COMPUTER" --pages "$PAGES"
```

Supply the unchanged response bodies of the host capture-readiness route
for exactly the distinct capture IDs, sorted by ID across all pages.
For more than 500 IDs, concatenate sorted batches, preserving each
response's original JSON encoding. Follow each cursor through its final
page. Use a consistent source copy. A cursor must equal the last ID on
its page. Receipt order, scope and set equality are checked across batches.
Use the canonical og_objects.canonical_id from the host as capture_id.
Each ID must round-trip through the object graph constructor for
choir.web_capture and encode the selected owner. Before freezing, set
owner_scope with newsroomfreeze.ReadinessOwnerScope(owner). Its wire
value is `choir.readiness.owner.v1:` followed by the owner digest.
The digest is `sha256:` plus the lowercase SHA-256 hex of the domain
`choir.readiness.owner.v1`, one NUL byte and the exact UTF-8 owner ID.
The report carries that digest and the equivalent digest with domain
`choir.readiness.computer.v1` for the computer. Freeze and verification
validate every capture in this scope. Unknown choir.readiness versions
refuse. General descriptive scopes can still replay but cannot satisfy
verify-readiness. Recreate pre-release readiness fixtures from their
source. Do not relabel an already frozen holdout.
These are comparison keys. Protect the inputs and establish provenance
independently. The encoded owner in a capture ID is reversible.

Why: Every delivery must agree with its capture's first observed ready
time. A stored vector or refusal can establish readiness after the last
edition. A repeat may arrive later than readiness. The comparison never
replaces a delivery clock with ingestion, last seen or publication time.
It refuses missing ingestion or readiness, private or non-live objects,
mis-scoped records, ambiguous counters and recorded writer losses.
Later deletion or supersession invalidates this live-only comparison even
when historical evidence remains. The stored ready time bounds visibility
from above after commit. It does not identify the instant of commit.
The command requires UTC microsecond host clocks, the compiled embedding
model and a known refusal class for a refused vector.

Replaced: Manual clock comparison. Existing acceptance commands remain
unchanged. The result does not certify delivery completeness or order,
the guest tape, content identity, writer continuity or custody. It cannot
recover absent observations. No deployed holdout has been verified.

Proof: TestCLIReadinessJoin first failed on an unknown command. Two
independently exhausted batches initially failed as well. Uncached local
race suites passed for the freeze command and newsroomfreeze, including
a one-microsecond mismatch, a repeated delivery and a late vector.
The pages are encoded synthetic structs. They do not exercise PostgreSQL
or the HTTP handler. Before the scope fix the verifier accepted five
refrozen fixtures with inconsistent ownership, kind or ID format. The
corrected refusal tests and both uncached race suites passed locally,
as did vet for the command.

Protected surfaces are offline evidence verification and aggregate
output. No new authority or heresy exception.

Undo: Revert the
command change. Source artifacts are untouched.

The [disposable PostgreSQL round trip](../evidence/k27-readiness-roundtrip-2026-12-30/README.md)
also passed locally. It verifies real capture writer IDs and three
unmodified handler responses, then removes the middle response and
requires refusal. The vector provider and clocks are fixtures.

Canonical web capture IDs encode the owner reversibly. The freeze command
now writes its canonical intake and scoped manifest with mode 0600. The
cut command uses the same mode for the desk evidence file. Before the
change all three permission checks found 0644. Afterward both local
uncached race suites and command vet passed. Existing files and stdout
redirection remain the caller's responsibility. Reverting the file mode
change restores 0644 for subsequent writes.

Four invalid capture fixtures and a malformed scope passed through the
old freeze producer. All now fail at freeze time. The comparison also
rejects a vector refusal attributed to the import path. Both uncached
race suites, vet and the PostgreSQL round trip passed again locally.
Reverting the shared scope change restores the CLI-only convention.

The shared staging writer now enforces 0600 before writing any file.
This covers the blind packet with its cited captures, the commitment,
the label receipt, all audits, diagnostic and normal usage, and acceptance.
Callers can no longer select wider modes. A replaced report acquires the
new private inode. Blind publication retains exclusive creation semantics.
Older copies elsewhere and stdout redirection remain outside this check.
The seven additional file checks first reproduced 0644, including a
replaced acceptance report. After the fix both uncached race suites,
vet and the local PostgreSQL handler comparison passed. Reverting the
shared writer change restores the different modes chosen by each caller.
