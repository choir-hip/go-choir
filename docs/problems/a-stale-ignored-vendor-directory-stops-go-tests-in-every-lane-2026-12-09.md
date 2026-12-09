# A stale, ignored vendor directory stops Go tests in every lane (2026-12-09)

Standing: governing | kind: happened | settled-by: `go test ./internal/podcastworker` with no flags passing in a lane made after the primary checkout's vendor/ is removed

## Problem

On 2026-12-09, two review seats (tstt-worker, and the graph track's capture-scope-diag) and two builders could not run any Go test in a lane. Each run stopped at module load with `modernc.org/sqlite@v1.48.2: is marked as explicit in vendor/modules.txt, but not explicitly required in go.mod`. The seats judged the tests by reading instead.

## Evidence

- `vendor/` is ignored (`.gitignore:41`) and not in the repo, and no script writes it into the tree: `scripts/cutover/vendor-hash.sh` vendors in a temporary copy, and the nix build vendors inside the derivation.
- The primary checkout holds a `vendor/` last written on 2026-10-30, when someone ran `go mod vendor` by hand. Since then `go.mod` moved, for example to `modernc.org/sqlite v1.49.0`.
- `lane new` clones the primary checkout copy-on-write, and the clone carries ignored files. 194 of the 202 lanes under `.lane/trees` have a `vendor/`, `tstt-worker` among them.
- With a `vendor/` present and a go.mod at Go 1.14 or later, `go` defaults to `-mod=vendor` and refuses when `vendor/modules.txt` disagrees with go.mod.
- CI has no `vendor/`, since it is ignored, so CI is unaffected. Only local runs in a lane or in the primary checkout fail.

## Belief

The cause is one stale generated directory in the primary checkout, copied into every lane. It is not a go.work file (there is none), not the flake's vendorHash, and not the seat's frozen copy. Confidence high: the error names vendor/modules.txt, and the file's date and contents match.

## Fix

Until `vendor/` is gone, run Go in a lane with `GOFLAGS=-mod=mod` (for example `GOFLAGS=-mod=mod go test -count=1 ./internal/...`). That makes go read go.mod and the module cache, as CI does. `docs/reference/LANE.md` says so under "Rules".

The lasting fix is to delete the generated `vendor/` from the primary checkout, so new lanes do not carry it, and from existing lanes when they are next used. It is ignored, generated and regenerable, but the primary checkout is the owner's, so the lead asks before deleting it there.

## Remaining error

None known. A lane made before the deletion keeps its copy until removed.
