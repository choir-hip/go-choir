# The effective-release report outlives its test and races another (2026-12-24)

Status: open; seen once. Mutation class of a fix: yellow or orange.

## Problem

`(*Runtime).reportEffectiveReleaseAsync` starts a goroutine that reads the
build commit (`internal/buildinfo`). In the agentcore tests one started by a
self-development base restore was still running when another test's cleanup
(`internal/agentcore/chain_bootstrap_test.go:47`) wrote that variable.

## Evidence

CI run 51566564741, shard 0 with the race detector: a data race charged to
`TestObservabilityHasTheSnapshotProducerBlock`, on a commit that touches only
the capture router.

## Belief

Only tests write the variable after start, so no computer is affected. The
goroutine is not waited for when its runtime stops; that was not checked.

## Remaining error

Not fixed. Until it is, the shard can fail now and then on any change.
