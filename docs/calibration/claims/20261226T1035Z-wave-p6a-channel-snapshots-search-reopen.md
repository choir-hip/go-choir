---
id: 20261226T1035Z-wave-p6a-channel-snapshots-search-reopen
recorded: 2026-12-26T10:35Z
who: implementation sub-agent (DeepSeek v4.1 Flash), wave P6a follow-up
kind: landing
p: 0.7
settle_by: 2026-12-29T12:00Z
evidence_source: the GitHub Actions lane CI run for this commit (or main CI after landing it), read with gh run view --json jobs, showing the internal/objectgraph and internal/store package tests pass, including the new scoped-row and Reopen tests
status: open
---
On the first GitHub Actions run for this commit, `go test ./internal/objectgraph`
and `go test ./internal/store` pass, including
`TestListObjectsByMetadataNewestWithRowIDOrdersTiesAndCarriesRowID`,
`TestGetObjectsByIDsWithMetadataFieldReadsRowIDAndValueTogether`,
`TestScopedObjectRowReadsApplyReaderGate`,
`TestEventChannelIndexSameTimestampBeyondWindow`,
`TestEventChannelIndexParityUnderRandomWrites` and
`TestSearchIndexResetsOnReopenOntoAnotherFile`. The doubt: the no-local-Go
instruction means these tests were only statically reviewed, and the full
`internal/store` suite previously timed out under load on the base.
