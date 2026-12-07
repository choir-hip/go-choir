# The placer's tombstone sweep is skipped under a catalog reading that is not authoritative (2026-12-07)

## Problem

On main the stop of a removed service (and the sweep that retries it) ran inside
`ServicePlacer.ApplyPass`, which returns at once when the catalog reading is not
authoritative (`internal/vmctl/service_placer.go`, the gate at the top of
`ApplyPass`). A service that was removed from the catalog, whose stop had not
landed, kept running while the reading was missing, unreadable or corrupt, and
nothing else would stop it.

## Evidence

Read from the code while designing S7a (docs/design/service-operator-stop-structural-assessment-2026-12-07.md, 3.6); no deployed case was seen. The test `TestOpAStopIsSentWhateverTheCatalogOrTheReadingSays` (its last block) pins the new behaviour; it was not run against main.

## Belief and remaining error

The reading is read once at start of vmctl, so the window is a vmctl that started with a bad file and a tombstone whose stop never landed. Fixed by S7a: the supervisor's down pass sends one `service_stop` per tick for every removed or operator-stopped row, depending on nothing but the row.

A second defect is NOT fixed by S7a and needs its own record: one malformed status (an unknown phase or an obeyed epoch above the epoch asked, which the site client turns into an untyped error) marks a whole site silent for the rest of the up pass.
