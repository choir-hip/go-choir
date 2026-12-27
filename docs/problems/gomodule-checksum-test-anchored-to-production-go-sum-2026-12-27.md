# Go module checksum test is anchored to the moving production go.sum (2026-12-27)

## Problem

CI run `52048622650` job `160934957051` (`Go Test (race, non-runtime shard 7)`)
failed in `internal/gomodule` at `TestHash1MatchesGoSum`:

```
gomodule_test.go:59: h1 h1:GzkhY7T5VNhEkwH0PVJgjz+fX1rhBrR7pRT3mDkpeCY= is not go.sum's line for github.com/dustin/go-humanize@v1.0.1
```

The exact 24-commit Go upgrade (`e3d2065996..78cec2b682`) was cherry-picked
without conflict onto main `5e0ea3e136`; `git range-diff` showed all 24 patches
identical (`=`). That upgrade moved root production `go.mod`/`go.sum`
`github.com/dustin/go-humanize` from `v1.0.1` to `v1.1.0` (through
`modernc.org/sqlite` v1.64.0's pinned runtime, commit `ab0277dfdb`). The
checksum test read Choir's production `../../go.sum` as its anchor for the
historical `go-humanize v1.0.1` testdata fixture, while the curated guest list
and fixture content did not change. `Hash1` was correct; the test anchor was
coupled to moving production dependencies.

## Evidence

- Before any fix on the integrated tree:
  `go test ./internal/gomodule -run TestHash1MatchesGoSum -count=1 -v` failed
  with the CI message above.
- `internal/gomodule/curated.txt` still has its single curated entry,
  `github.com/pmezard/go-difflib v1.0.1-0.20181226105442-5d4384ee4fb2`
  `h1:Jamvg5psRIccs7FGNTlIRMkT8wgtp5eCXdBlqhYGL6U=`. Its testdata copy hashes
  to that value and matches the checksum database via
  `scripts/check-curated-go-modules` (`curated-go-modules: ok`).
- `internal/gomodule/testdata/gomod/github.com/dustin/go-humanize@v1.0.1` is a
  test fixture, not a curated guest module. Its historical zip line
  `h1:GzkhY7T5VNhEkwH0PVJgjz+fX1rhBrR7pRT3mDkpeCY=` (and go.mod sum
  `h1:Mu1zIs6XwVuF/gI1OepvI0qD18qycQx+mFykh5fBlto=`) was verified with a fresh
  module cache against `sum.golang.org` via `go mod download`; the go-difflib
  fixture line was verified the same way and by the curated checker.

## Belief

The test should use a fixture-local `go.sum` containing the checksum-database
historical h1 lines for the fixture modules and every curated entry, not the
moving production `go.sum`. Requiring every curated entry to have a line there
and asserting that a tampered fixture no longer matches the anchor or passes
`Verify` preserves an independent Go checksum anchor without relaxing the gate
or touching production module sums, curated entries, module contents, or
permissions.

## Remaining error

Local targeted tests and `scripts/gates --ci` (85 portable checks with Homebrew
GNU coreutils on `PATH`) passed; the 4 local-only and 16 nix gates were not run
under the no-heavy-build instruction, and no full lane suite, build, push, or
deploy was run here. Adding a curated module later must add its verified line
to the fixture-local `go.sum` as well as `curated.txt`. The
`scripts/check-curated-go-modules --list` path argument is resolved after it
changes into its temporary work directory, so fixture-file verification used
an absolute path; the checker itself was left unchanged.
