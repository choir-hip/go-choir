---
id: 20261210T0551Z-exact-pin-0aaf1c792-compiles-first-try
recorded: 2026-12-10T05:51Z
who: lane t3/audit-bump-exact-upstream
kind: landing
p: 0.5
settle_by: 2026-12-14T00:00Z
evidence_source: the lead's first build-tree run at pin 0aaf1c792 (setup-exact.sh, check-exact-pin.sh, contract build, exact.sh ios, the Android lab-one build), its log cited
status: settled
settled: 2026-12-10T07:38Z
outcome: false
evidence: First qa-mac run at 0aaf1c792: setup-exact.sh, check-exact-pin.sh, contract build, and iOS lab-one build all passed with zero source changes; Android lab-one failed in upstream expo/exact host/painted/src/canvas/reader.rs:70:17 (E0308 match arm bool vs ()), requiring local patch 0004-android-painted-reader-match-unit.patch (after which Android APK built in 206.4s).
brier: 0.25
---
With the pin moved to 0aaf1c792 by reading only (patch 0001 dropped, 0002 re-made, `ExactSessionOwner.claim` and `DeckMediaEngine` adapted, no contract changed), the lead's first run in the build tree, with no further source change: `setup-exact.sh` applies 0002 and 0003, `check-exact-pin.sh` passes, `contract build app.contract --json --errors-only` reports no error, the iOS app compiles ("Build complete") and the Android lab-one APK builds. False if any of the five needs a source change in this repo first; a machine fault (disk, a refused simulator install after compiling, a network fetch) that a rerun clears does not count against it.
