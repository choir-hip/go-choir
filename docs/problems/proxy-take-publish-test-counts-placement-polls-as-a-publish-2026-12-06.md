# A proxy test counts background placement polls as a publish that got through (2026-12-06)

Standing: governing | kind: happened | settled-by: the test's stub telling a publish from a poll, and thirty green runs of the race shard after it

## Problem

`TestTakePublishNamesPublisherFromCredentialOnly` in `internal/proxy` failed
once in CI on a change that does not touch the proxy, and passed on the next
two runs of the same commit.

## Evidence

- Run 47644525314 (the lane run of `fdfb0e78e`, the service VM contract,
  which nothing calls), job "Go Test (race, non-runtime shard 7)":
  `takes_test.go:174: a refused publish reached corpusd:` followed by a list
  whose entries are `GET /internal/vmctl/placements` with empty bodies.
- The same commit passed the landing's verify run 47646779453 and the run on
  main 47649241330.
- Cost: the landing could not use the lane's green run in place of its local
  gates and waited eleven minutes for a second full run.

## Belief

The test's stub upstream records every request it receives and the
assertion treats any recorded request as the refused publish arriving. A
background poll of the placement list, made by the proxy under test on its
own timer, lands in the same stub when the race detector slows the test
enough for the timer to fire. The publish was refused; the test miscounted.
This is read from the failure text alone; the test's code was not read.

## Remaining error

Whether the poll can really reach that stub, and whether other tests in the
file share the stub and the assumption. Until it is fixed, a lane run can
fail on it and cost a landing its shortcut.
