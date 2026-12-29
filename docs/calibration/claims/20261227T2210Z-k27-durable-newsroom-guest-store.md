---
id: 20261227T2210Z-k27-durable-newsroom-guest-store
recorded: 2026-12-27T22:10Z
who: implementation sub-agent
kind: experiment
p: 0.8
settle_by: 2027-01-10T00:00Z
evidence_source: Local bounded go test of internal/newsroom using disposable guest SQLite stores and a deterministic evidence research executor (no provider calls)
status: open
---
On disposable real guest stores (`internal/store` state.db) the durable
newsroom adapter will persist Sports/front trajectories, worldmachine
sources/events/citations/settlements and revision identities, dedupe
cross-desk research precommitment into one record with attributed reports, and
derive answers from captured evidence instead of `Scenario.Research`; a clean
reopen will write no new records or call the research executor, stop/reopen
incremental processing will reproduce the uninterrupted receipt digest and
earlier-edition witness, a persisted open obligation will close once as
`interrupted by a restart` without resuming, and a production-shaped
`CaptureIngestInput` adapter will match scenario receipt parity while
duplicate batch/capture/repost deliveries after reopen add no wake, revision,
research call or duplicate subscription match. Any failure of those
assertions makes the claim false; live activation, model quality and K23
recovery parity are outside this claim.
