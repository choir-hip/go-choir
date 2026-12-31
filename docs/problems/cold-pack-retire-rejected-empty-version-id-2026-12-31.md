# Paper cold pack retirement rejected empty versions

Standing: undecided | kind: happened | settled-by: pending Paper canary and health check

The supplied Node B trace shows that the host exported 5,000 source references
older than 30 days (16,557,560 logical bytes, 1,701,261 compressed), then
`apply-guest-pack-plan --dry-run` failed with
`cold pack retirement: invalid or unordered item 0`. All 5,000 sampled rows
per kind had empty versions and populated hashes across choir.source_ref,
choir.source_entity, choir.wm_backing and choir.wm_citation.

The pack accepts empty versions but the projection required a nonempty one.
SQLite already compares the version and hash literally. An empty version
should match only an empty version. Export reports also omit the pack ID
needed for the next command. Actual page recovery remains unmeasured.

## Failure list

- Planning or replay rejects an empty version, or accepts malformed UTF-8,
  padded versions, missing canonical IDs or empty hashes.
- Retirement deletes a version-only or hash-only rewrite, leaves derived
  keys behind, diverges on replay or loses rows during offline recovery.
- The reported ID differs from the compressed pack digest, or an empty ID
  appears in the list.
- A 256-page pass leaves free pages behind. Check live reclamation and
  Paper health after increasing the bound to 1,024 pages.
