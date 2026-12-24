# A deploy with no guest change restarted every computer on Node A (2026-12-08)

Standing: governing | kind: happened | settled-by: a deploy whose guest content digest is unchanged leaves every Node A computer's boot epoch where it was

## Problem

The witness definition (`f7c88b97d`) landed at about 19:35Z. It changed
no guest content. The deploy still restarted all five computers placed
on Node A in place, at 19:36:55Z to 19:37:44Z, each for about 11 to 14
seconds.

## Evidence

- `scripts/guest-content-digest` gives `sha256:d313231c…` at both
  `1ed24bc5e` (the deploy before) and `f7c88b97d`.
- Home's vmctl log has five "refresh in place of" lines. Each one moves
  from release `gaaxahjg…` to `39r2by2i…`, and home moved from `p20x9mxg…`
  to `sd6f9f1m…`. The site watch reports each one refreshed.
- The commit touched only `witness/`, `scripts/` (the witness scripts and
  `scripts/gates`), `.github/scripts/` (`ci-docs-like-paths` and
  `deploy-impact-classify` and its test) and docs.
- The deploy before, `1ed24bc5e`, also restarted all five, at 18:05Z to
  18:06Z. B0 (`d2acfc30a`, a Node A package change) restarted none.

## Belief

The guest release's store path depends on something outside what the
content digest covers. A deploy that changes nothing the guest runs
still yields a new release, and the site watch then restarts every
computer that is behind it. It is not yet known which input does it.

## Remaining error

- The input is named (read in code, 2026-12-08): the release id is the
  store-path hash of `guest-image`, which embeds the build commit, so any
  commit that rebuilds the host closure mints a new id, while
  `floor_digest` is commit-free. The site watch and `RefreshInPlace`
  compared `RunningRelease` with `LaunchRelease` by id. Fixed by comparing
  the releases' `content_digest` (a new release.json field, the whole guest
  fileset without the commit stamp; not `floor_digest`, which leaves out
  autoputer, frontend and skills) when both are known; not yet proved on
  staging.
- Whether the 18:05Z restarts were owed (the snapshot fix's code) is not
  checked.
- A release whose `content_digest` cannot be read on either side (every
  release built before the field) is still refreshed on an id change (an
  unknown is not "the same").
- The home-side deploy refresh (`internal/vmctl/deploy_refresh_retry.go:573`)
  still compares ids and commits. **Shown on 2026-12-24**: the deploy of
  `420e80815` (app source and docs) named no refresh
  (`deploy_active_vm_refresh=false`, "Skipping active computer refresh"), but its
  host deploy moved the guest pointers at 16:47:13Z, and at 16:49:48Z vmctl's
  retry sweep restarted the Paper (`cause=refresh`, target `420e80815`). The
  releases before and after have the same `content_digest`: single image
  `846cc43d…`, layered `330edf27…`. The likely entry (read in code, not in a
  trace) is `ringWalkState.observeRelease` (`internal/vmctl/ring_walk.go`), which
  starts a walk for any new release id. Candidate: a deploy leaves the pointer
  where it is when the new image's `content_digest` equals the current one's.
