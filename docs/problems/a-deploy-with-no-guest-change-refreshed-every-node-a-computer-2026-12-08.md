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

- The input that changed the release is not named.
- Whether the 18:05Z restarts were owed (the snapshot fix's code) is not
  checked.
- Until this is fixed, every landing that rebuilds the guest release
  interrupts each Node A computer for about 12 seconds. The owner allows
  a few minutes' interruption, so landings continue.
